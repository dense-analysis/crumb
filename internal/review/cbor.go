package review

import (
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"unicode/utf8"
)

// CRUMB uses definite-length CBOR with small unsigned integer map keys.
const (
	cborUint  = 0x00
	cborBytes = 0x40
	cborText  = 0x60
	cborArray = 0x80
	cborMap   = 0xa0
)

// cborWriter encodes one hunk annotation in a fixed field order.
type cborWriter struct {
	data []byte // Encoded fields, with each map size filled in as its keys are written.
	bad  bool   // Whether a field cannot be encoded in a valid annotation.
}

// head appends a CBOR integer or length using the shortest available width.
func (w *cborWriter) head(kind byte, n int) {
	switch {
	case n < 0:
		w.bad = true
	case n < 24:
		w.data = append(w.data, kind|byte(n))
	case n <= math.MaxUint8:
		w.data = append(w.data, kind|24, byte(n))
	case n <= math.MaxUint16:
		w.data = binary.BigEndian.AppendUint16(append(w.data, kind|25), uint16(n))
	case uint64(n) <= math.MaxUint32:
		w.data = binary.BigEndian.AppendUint32(append(w.data, kind|26), uint32(n))
	default:
		w.data = binary.BigEndian.AppendUint64(append(w.data, kind|27), uint64(n))
	}
}

// object reserves a one-byte map header for up to five known fields.
func (w *cborWriter) object() int {
	w.data = append(w.data, cborMap)
	return len(w.data) - 1
}

// key increments the map size and appends its next integer key.
func (w *cborWriter) key(at int, key byte) {
	w.data[at]++
	w.data = append(w.data, key)
}

// strings writes the optional text fields shared by blocks, groups and review metadata.
func (w *cborWriter) strings(at int, fields ...string) {
	for i, value := range fields {
		if value == "" {
			continue
		}
		if len(value) > maxAnnotationSize-len(w.data) || !utf8.ValidString(value) {
			w.bad = true
			return
		}
		w.key(at, byte(i+1))
		w.head(cborText, len(value))
		w.data = append(w.data, value...)
	}
}

// preview writes a block or group with the optional open reason before the size.
func (w *cborWriter) preview(size int, open OpenReason, p Preview) {
	at := w.object()
	if open != 0 {
		w.key(at, 4)
		w.head(cborUint, int(open))
	}
	w.key(at, 0)
	w.head(cborUint, size)
	w.strings(at, p.Brief, p.Replacement, string(p.Focus))
}

// encodeCBOR serializes the optional blocks, group and review metadata for a hunk.
func encodeCBOR(h packedHunk) ([]byte, error) {
	var w cborWriter
	root := w.object()
	if len(h.Blocks) != 0 {
		w.key(root, 0)
		w.head(cborArray, len(h.Blocks))
		for _, b := range h.Blocks {
			w.preview(b.Size, b.Open, b.Preview)
			if w.bad || len(w.data) > maxAnnotationSize {
				break
			}
		}
	}
	if g := h.Group; g != nil {
		w.key(root, 1)
		w.preview(g.Count, 0, Preview{Brief: g.Brief, Replacement: g.Replacement, Focus: g.Focus})
	}
	if m := h.Review; m != nil {
		w.key(root, 2)
		at := w.object()
		w.key(at, 0)
		w.head(cborBytes, len(m.Digest))
		w.data = append(w.data, m.Digest[:]...)
		w.strings(at, m.Title, m.Model, m.Notice)
		if m.Status != 0 {
			w.key(at, 4)
			w.head(cborUint, int(m.Status))
		}
	}
	if w.bad {
		return nil, errors.New("invalid or oversized CRUMB annotation field")
	}
	return w.data, nil
}

// cborReader consumes only the fields of CRUMB's fixed schema and validates unknown optional values.
type cborReader struct {
	data []byte // Unconsumed bytes within the bounded annotation.
	bad  bool   // Sticky failure flag for malformed or unsupported values.
}

// argument reads the integer or definite length of a field of the expected major type.
func (r *cborReader) argument(kind byte) uint64 {
	if len(r.data) == 0 || r.data[0]&0xe0 != kind {
		r.bad = true
		return 0
	}
	info := r.data[0] & 31
	r.data = r.data[1:]
	if info < 24 {
		return uint64(info)
	}
	width := 1 << (info - 24)
	if info > 27 || width > len(r.data) {
		r.bad = true
		return 0
	}
	var n uint64
	for _, b := range r.data[:width] {
		n = n<<8 | uint64(b)
	}
	r.data = r.data[width:]
	if kind == 0xe0 && info == 24 && n < 32 {
		r.bad = true
	}
	return n
}

// bounded checks a length or integer against its limit before conversion to int.
func (r *cborReader) bounded(kind byte, limit int) int {
	n := r.argument(kind)
	if n > uint64(limit) {
		r.bad = true
		return 0
	}
	return int(n)
}

// bytes consumes a byte or text string and verifies the encoding of textual values.
func (r *cborReader) bytes(kind byte) []byte {
	n := r.argument(kind)
	if n > uint64(len(r.data)) {
		r.bad = true
		return nil
	}
	value := r.data[:n]
	r.data = r.data[n:]
	if kind == cborText && !utf8.Valid(value) {
		r.bad = true
	}
	return value
}

// textField decodes UTF-8 text into the field's declared type.
func textField[T ~string](r *cborReader, dst *T) func() {
	return func() { *dst = T(r.bytes(cborText)) }
}

// object dispatches each unique unsigned key to the field reader at its index.
func (r *cborReader) object(depth int, fields ...func()) {
	var seen [64]uint64
	for i := range r.bounded(cborMap, len(seen)) {
		key := r.argument(cborUint)
		if r.bad || slices.Contains(seen[:i], key) {
			r.bad = true
			return
		}
		seen[i] = key
		if key < uint64(len(fields)) {
			fields[key]()
		} else {
			r.skip(depth)
		}
	}
}

// skip validates an unknown field without retaining it, including nested maps and arrays.
func (r *cborReader) skip(depth int) {
	if len(r.data) == 0 {
		r.bad = true
		return
	}
	kind := r.data[0] & 0xe0
	if depth >= 16 && (kind == cborMap || kind == cborArray) {
		r.bad = true
		return
	}
	switch kind {
	case cborMap:
		r.object(depth + 1)
	case cborArray:
		r.skipArray(depth + 1)
	case cborBytes, cborText:
		r.bytes(kind)
	case 0xc0: // Semantic tags are forbidden, including inside extensions.
		r.bad = true
	default:
		r.argument(kind)
	}
}

// skipArray checks each nested extension value and stops at the first malformed item.
func (r *cborReader) skipArray(depth int) {
	for range r.bounded(cborArray, len(r.data)) {
		r.skip(depth)
		if r.bad {
			return
		}
	}
}

// blocks reads complete block decisions without allocating from an unchecked array length.
func (r *cborReader) blocks() []annotation {
	// Even a block with no preview needs a one-entry map, a key and a row count.
	n := r.bounded(cborArray, len(r.data)/3)
	blocks := make([]annotation, n)
	for i := range blocks {
		b := &blocks[i]
		r.object(3,
			func() { b.Size = r.bounded(cborUint, math.MaxInt) },
			textField(r, &b.Brief), textField(r, &b.Replacement), textField(r, &b.Focus),
			func() { b.Open = OpenReason(r.bounded(cborUint, math.MaxUint8)) },
		)
		if r.bad || b.Size == 0 {
			r.bad = true
			return nil
		}
	}
	return blocks
}

// decodeCBOR reads a single hunk and rejects trailing bytes after its final field.
func decodeCBOR(data []byte) (*packedHunk, error) {
	r := cborReader{data: data}
	var h packedHunk
	r.object(1,
		func() { h.Blocks = r.blocks() },
		func() {
			g := new(Group)
			r.object(2, func() { g.Count = r.bounded(cborUint, math.MaxInt) },
				textField(&r, &g.Brief), textField(&r, &g.Replacement), textField(&r, &g.Focus))
			h.Group = g
		},
		func() {
			m := new(packedReview)
			var digest []byte
			r.object(2, func() { digest = r.bytes(cborBytes) },
				textField(&r, &m.Title), textField(&r, &m.Model), textField(&r, &m.Notice),
				func() { m.Status = Status(r.bounded(cborUint, math.MaxUint8)) })
			if len(digest) != len(m.Digest) {
				r.bad = true
				return
			}
			copy(m.Digest[:], digest)
			h.Review = m
		},
	)
	if r.bad || len(r.data) != 0 {
		return nil, errors.New("invalid " + annotationName + " data")
	}
	return &h, nil
}
