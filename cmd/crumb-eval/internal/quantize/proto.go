package quantize

import (
	"encoding/binary"
	"fmt"
)

// field retains an ONNX protobuf field so untouched graph data can be copied verbatim.
type field struct {
	number uint64 // Field number in its enclosing message.
	value  uint64 // Unsigned value of a varint field.
	data   []byte // Contents of a length-delimited field.
	raw    []byte // Complete encoded field including tag and length.
}

// decode reads the two wire types used at the model, graph, node and tensor levels of the pinned export.
func decode(data []byte) ([]field, error) {
	var fields []field
	for len(data) > 0 {
		tag, n := binary.Uvarint(data)
		if n <= 0 || tag < 8 {
			return nil, fmt.Errorf("invalid ONNX field tag")
		}
		value, m := binary.Uvarint(data[n:])
		if m <= 0 {
			return nil, fmt.Errorf("invalid ONNX field value")
		}
		pos := n + m
		f := field{number: tag >> 3}
		switch tag & 7 {
		case 0:
			f.value = value
		case 2:
			if value > uint64(len(data)-pos) {
				return nil, fmt.Errorf("truncated ONNX field %d", f.number)
			}
			f.data = data[pos : pos+int(value)]
			pos += int(value)
		default:
			return nil, fmt.Errorf("unsupported ONNX wire type %d", tag&7)
		}
		f.raw = data[:pos]
		fields = append(fields, f)
		data = data[pos:]
	}
	return fields, nil
}

// message appends fields in wire order to a protobuf message.
type message []byte

// integer appends an integer or enum field.
func (m message) integer(number, value uint64) message {
	m = binary.AppendUvarint(m, number<<3)
	return binary.AppendUvarint(m, value)
}

// header starts a length-delimited field whose bytes follow immediately.
func (m message) header(number uint64, length int) message {
	m = binary.AppendUvarint(m, number<<3|2)
	return binary.AppendUvarint(m, uint64(length))
}

// bytes appends a string or nested message.
func (m message) bytes(number uint64, data []byte) message {
	return append(m.header(number, len(data)), data...)
}
