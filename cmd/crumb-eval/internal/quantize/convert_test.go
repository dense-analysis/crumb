package quantize

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// floats encodes row-major FP32 values for a small synthetic tensor.
func floats(values ...float32) []byte {
	var data []byte
	for _, x := range values {
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(x))
	}
	return data
}

// TestConvert checks quantized weights, scale shapes and all operator connections in a miniature graph.
func TestConvert(t *testing.T) {
	var graph message
	graph = graph.node("Gather", []string{"table", "ids"}, "rows")
	graph = graph.node("MatMul", []string{"rows", "projection"}, "hidden")
	graph = graph.node("MatMul", []string{"hidden", "other"}, "scores")
	graph = graph.tensor("table", floatType, []uint64{2, 2}, floats(127, -127, .5, 1.5))
	graph = graph.tensor("projection", floatType, []uint64{2, 3}, floats(127, -254, 0, -2.5, 3, 0))
	graph = graph.tensor("bias", floatType, []uint64{2}, floats(1, 2))

	dir := t.TempDir()
	source, dest := filepath.Join(dir, "model.onnx"), filepath.Join(dir, "int8.onnx")
	model := message{}.integer(1, 7).bytes(modelGraph, graph).bytes(8, []byte{16, 14})
	if err := os.WriteFile(source, model, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Convert(t.Context(), source, dest); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	expected := message{}.integer(1, 7).bytes(modelGraph, expectedGraph()).bytes(8, []byte{16, 14})
	if !bytes.Equal(got, expected) {
		t.Fatal("converted graph differs from expected INT8 operators or tensors")
	}
	input, err := os.ReadFile(source)
	if err != nil || !bytes.Equal(input, model) {
		t.Fatalf("source changed after conversion: %v", err)
	}
}

// expectedGraph preserves a nonconstant attention product and a one-dimensional bias alongside the converted weights.
func expectedGraph() message {
	var g message
	g = g.node("Gather", []string{"table", "ids"}, "table_int8")
	g = g.node("DequantizeLinear", []string{"table_int8", "table_scale", "table_zero"}, "rows")
	g = g.node("DynamicQuantizeLinear", []string{"rows"}, "projection_a", "projection_a_scale", "projection_a_zero")
	g = g.node("MatMulInteger", []string{
		"projection_a", "projection", "projection_a_zero", "projection_zero",
	}, "projection_product")
	g = g.node("Cast", []string{"projection_product"}, "projection_float")
	g = g.node("Mul", []string{"projection_a_scale", "projection_scale"}, "projection_combined")
	g = g.node("Mul", []string{"projection_float", "projection_combined"}, "hidden")
	g = g.node("MatMul", []string{"hidden", "other"}, "scores")
	g = g.tensor("table", int8Type, []uint64{2, 2}, []byte{127, 129, 0, 2})
	g = g.tensor("table_scale", floatType, nil, floats(1))
	g = g.tensor("table_zero", int8Type, nil, []byte{0})
	g = g.tensor("projection", int8Type, []uint64{2, 3}, []byte{127, 129, 0, 254, 2, 0})
	g = g.tensor("projection_scale", floatType, []uint64{3}, floats(1, 2, 1))
	g = g.tensor("projection_zero", int8Type, []uint64{3}, []byte{0, 0, 0})
	return g.tensor("bias", floatType, []uint64{2}, floats(1, 2))
}

// TestRejectInvalidModel ensures faulty inputs or cancellation never publish an INT8 graph.
func TestRejectInvalidModel(t *testing.T) {
	dir := t.TempDir()
	source, dest := filepath.Join(dir, "input"), filepath.Join(dir, "output")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Convert(ctx, source, dest); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled context, got %v", err)
	}
	node := message{}.node("MatMul", []string{"a", "b"}, "c")
	badShape := node.tensor("b", floatType, []uint64{1, 0}, floats(1))
	nonfinite := node.tensor("b", floatType, []uint64{1, 1}, floats(float32(math.NaN())))
	for _, input := range []message{
		{0}, {8}, {13, 1}, {58, 2, 0}, {58, 0},
		message{}.bytes(modelGraph, badShape),
		message{}.bytes(modelGraph, nonfinite),
	} {
		if err := os.WriteFile(source, input, 0600); err != nil {
			t.Fatal(err)
		}
		if err := Convert(t.Context(), source, dest); err == nil {
			t.Fatalf("accepted invalid model %x", input)
		}
		if _, err := os.Stat(dest); !os.IsNotExist(err) {
			t.Fatal("created output from an invalid graph")
		}
	}
}
