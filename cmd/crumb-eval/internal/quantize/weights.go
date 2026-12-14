package quantize

import (
	"encoding/binary"
	"fmt"
	"math"
)

const (
	floatType = 1 // ONNX TensorProto.FLOAT.
	int8Type  = 3 // ONNX TensorProto.INT8.
)

// matrix is an FP32 initializer that supplies a constant input to a graph operator.
type matrix struct {
	name string   // Tensor name used by the consuming node.
	dims []uint64 // Row count followed by column count in the serialized tensor.
	raw  []byte   // Little-endian float32 values in row-major order.
}

// readMatrix selects two-dimensional FP32 weights and checks their declared shape.
func readMatrix(data []byte) (matrix, error) {
	fields, err := decode(data)
	if err != nil {
		return matrix{}, err
	}
	var w matrix
	var dtype uint64
	for _, f := range fields {
		switch f.number {
		case 1:
			w.dims = append(w.dims, f.value)
		case 2:
			dtype = f.value
		case 8:
			w.name = string(f.data)
		case 9:
			w.raw = f.data
		}
	}
	if dtype != floatType || len(w.dims) != 2 {
		return matrix{}, nil
	}
	if !w.valid() {
		return matrix{}, fmt.Errorf("invalid dimensions for ONNX initializer %q", w.name)
	}
	return w, nil
}

// valid checks that the matrix fits its byte buffer without multiplying untrusted dimensions.
func (w matrix) valid() bool {
	count := uint64(len(w.raw) / 4)
	columns := w.dims[1]
	return w.name != "" && count > 0 && len(w.raw)%4 == 0 && columns > 0 &&
		count%columns == 0 && count/columns == w.dims[0]
}

// scales returns symmetric INT8 scales for each output column or for the entire embedding table.
func (w matrix) scales(channels int) ([]float32, error) {
	scales := make([]float32, channels)
	for start := 0; start < len(w.raw)/4; start += channels {
		for j, peak := range scales {
			bits := binary.LittleEndian.Uint32(w.raw[(start+j)*4:])
			magnitude := math.Float32frombits(bits & 0x7fffffff)
			scales[j] = max(peak, magnitude)
		}
	}
	for i, peak := range scales {
		if math.IsInf(float64(peak), 0) || math.IsNaN(float64(peak)) {
			return nil, fmt.Errorf("non-finite ONNX weight in %q", w.name)
		}
		scales[i] = peak / 127
		if scales[i] == 0 {
			scales[i] = 1
		}
	}
	return scales, nil
}

// quantize replaces a matrix with signed bytes, its scales and the corresponding zero points.
func (w matrix) quantize(perColumn bool) ([]byte, error) {
	channels := 1
	var shape []uint64
	if perColumn {
		channels = int(w.dims[1])
		shape = w.dims[1:]
	}
	scales, err := w.scales(channels)
	if err != nil {
		return nil, err
	}
	// The verified source buffer is private and each weight feeds exactly one node.
	values := w.raw[:len(w.raw)/4]
	for start := 0; start < len(values); start += channels {
		for j, scale := range scales {
			x := math.Float32frombits(binary.LittleEndian.Uint32(w.raw[(start+j)*4:]))
			values[start+j] = byte(int8(math.RoundToEven(float64(x / scale))))
		}
	}
	scaleBytes := make([]byte, 0, channels*4)
	for _, scale := range scales {
		scaleBytes = binary.LittleEndian.AppendUint32(scaleBytes, math.Float32bits(scale))
	}
	// Pack the tensors into the unused part of the source buffer.
	result := message(w.raw[len(values):len(values):len(w.raw)])
	result = result.tensor(w.name, int8Type, w.dims, values)
	result = result.tensor(w.name+"_scale", floatType, shape, scaleBytes)
	return result.tensor(w.name+"_zero", int8Type, shape, make([]byte, channels)), nil
}

// tensor appends one raw TensorProto to the graph's list of initializers.
func (m message) tensor(name string, dtype uint64, shape []uint64, data []byte) message {
	var t message
	for _, dim := range shape {
		t = t.integer(1, dim)
	}
	t = t.integer(2, dtype).bytes(8, []byte(name))
	t = t.header(9, len(data))
	m = m.header(graphInitializer, len(t)+len(data))
	m = append(m, t...)
	return append(m, data...)
}
