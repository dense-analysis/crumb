// Package quantize converts the verified Redis embedding graph to dynamic INT8 ONNX.
package quantize

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
)

const (
	modelGraph       = 7 // ModelProto.graph.
	graphNode        = 1 // GraphProto.node.
	graphInitializer = 5 // GraphProto.initializer.
)

// Convert writes a private INT8 graph from a verified langcache-embed-v2 export.
func Convert(ctx context.Context, source, dest string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	model, err := decode(data)
	if err != nil {
		return err
	}
	graph, err := graphFields(model)
	if err != nil {
		return err
	}
	if err := rewrite(ctx, graph); err != nil {
		return err
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if err := writeModel(out, model, graph); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// graphFields locates the graph in an ONNX ModelProto.
func graphFields(model []field) ([]field, error) {
	for _, f := range model {
		if f.number == modelGraph {
			return decode(f.data)
		}
	}
	return nil, fmt.Errorf("missing ONNX graph")
}

// writeModel streams the revised graph and original model metadata to the destination.
func writeModel(out io.Writer, model, graph []field) error {
	var size int
	for _, f := range graph {
		size += len(f.raw)
	}
	w := bufio.NewWriter(out)
	for _, f := range model {
		if f.number != modelGraph {
			_, _ = w.Write(f.raw)
			continue
		}
		_, _ = w.Write(message{}.header(modelGraph, size))
		for _, part := range graph {
			_, _ = w.Write(part.raw)
		}
	}
	return w.Flush()
}

// operation links an initializer to the activation or indices used by its consumer.
type operation struct {
	index  int    // Position of this node in the original graph.
	kind   string // MatMul for a projection or Gather for the embedding lookup.
	input  string // Name of the nonconstant input.
	output string // Result name retained for all downstream consumers.
}

// targets indexes the operators that may consume a constant matrix.
func targets(graph []field) (map[string]operation, error) {
	ops := make(map[string]operation)
	for i, f := range graph {
		if f.number != graphNode {
			continue
		}
		name, op, err := parseNode(f.data)
		if err != nil {
			return nil, err
		}
		if name != "" {
			op.index = i
			ops[name] = op
		}
	}
	return ops, nil
}

// parseNode returns the weight name and wiring for a projection or a table lookup.
func parseNode(data []byte) (string, operation, error) {
	fields, err := decode(data)
	if err != nil {
		return "", operation{}, err
	}
	var op operation
	var inputs []string
	for _, f := range fields {
		switch f.number {
		case 1:
			inputs = append(inputs, string(f.data))
		case 2:
			op.output = string(f.data)
		case 4:
			op.kind = string(f.data)
		}
	}
	if len(inputs) == 2 {
		switch op.kind {
		case "MatMul":
			op.input = inputs[0]
			return inputs[1], op, nil
		case "Gather":
			op.input = inputs[1]
			return inputs[0], op, nil
		}
	}
	return "", operation{}, nil
}

// rewrite converts constant weights and their consumers while preserving attention products between activations.
func rewrite(ctx context.Context, graph []field) error {
	ops, err := targets(graph)
	if err != nil {
		return err
	}
	converted := 0
	for i, f := range graph {
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.number != graphInitializer {
			continue
		}
		weight, err := readMatrix(f.data)
		if err != nil {
			return err
		}
		op, ok := ops[weight.name]
		if !ok {
			continue
		}
		graph[i].raw, err = weight.quantize(op.kind == "MatMul")
		if err != nil {
			return err
		}
		graph[op.index].raw = op.nodes(weight.name)
		converted++
	}
	if converted == 0 {
		return fmt.Errorf("no quantizable ONNX weights")
	}
	return nil
}

// nodes yields integer operations whose final result has the original FP32 type and name.
func (op operation) nodes(weight string) message {
	q, scale, zero := weight+"_int8", weight+"_scale", weight+"_zero"
	var nodes message
	if op.kind == "Gather" {
		nodes = nodes.node("Gather", []string{weight, op.input}, q)
		return nodes.node("DequantizeLinear", []string{q, scale, zero}, op.output)
	}

	activation, aScale, aZero := weight+"_a", weight+"_a_scale", weight+"_a_zero"
	product, combined := weight+"_product", weight+"_combined"
	nodes = nodes.node("DynamicQuantizeLinear", []string{op.input}, activation, aScale, aZero)
	nodes = nodes.node("MatMulInteger", []string{activation, weight, aZero, zero}, product)
	nodes = nodes.node("Cast", []string{product}, weight+"_float")
	nodes = nodes.node("Mul", []string{aScale, scale}, combined)
	return nodes.node("Mul", []string{weight + "_float", combined}, op.output)
}

// node appends an ONNX NodeProto with the specified inputs and outputs.
func (m message) node(kind string, inputs []string, outputs ...string) message {
	var n message
	for _, name := range inputs {
		n = n.bytes(1, []byte(name))
	}
	for _, name := range outputs {
		n = n.bytes(2, []byte(name))
	}
	n = n.bytes(4, []byte(kind))
	if kind == "Cast" {
		// AttributeProto names the INT attribute "to" and sets its value to FLOAT.
		attr := message{}.bytes(1, []byte("to")).integer(3, floatType).integer(20, 2)
		n = n.bytes(5, attr)
	}
	return m.bytes(graphNode, n)
}
