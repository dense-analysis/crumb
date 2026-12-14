package review

import (
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
)

// packedHunk holds the optional fields encoded in a hunk header.
type packedHunk struct {
	Blocks []annotation  // Row partitions, omitted for a single unannotated block.
	Group  *Group        // Optional group beginning at this hunk.
	Review *packedReview // Review metadata included once per patch.
}

// packedReview stores the patch identity and display metadata in CBOR.
type packedReview struct {
	Digest [sha256.Size]byte // SHA-256 of the unannotated patch.
	Review                   // Only the review metadata is encoded here.
}

const maxAnnotationSize = 1 << 20

// hunkEncoder reuses compression state across annotations in one patch.
type hunkEncoder struct {
	buffer bytes.Buffer  // Scratch space for the compressed payload.
	writer *flate.Writer // Deflate writer reset between hunks.
}

// encode returns an encoded hunk payload, using compression when it saves space.
func (e *hunkEncoder) encode(h packedHunk) ([]byte, error) {
	data, err := encodeCBOR(h)
	if err != nil {
		return nil, err
	}
	if len(data) > maxAnnotationSize {
		return nil, errors.New("CRUMB hunk annotation exceeds size limit")
	}
	codec := byte('b')
	if len(data) >= 96 {
		e.buffer.Reset()
		if e.writer == nil {
			e.writer, err = flate.NewWriter(&e.buffer, flate.BestSpeed)
			if err != nil {
				return nil, err
			}
		} else {
			e.writer.Reset(&e.buffer)
		}
		if _, err := e.writer.Write(data); err != nil {
			return nil, err
		}
		if err := e.writer.Close(); err != nil {
			return nil, err
		}
		if e.buffer.Len() < len(data) {
			data, codec = e.buffer.Bytes(), 'z'
		}
	}
	return base64.RawURLEncoding.AppendEncode([]byte{codec}, data), nil
}

// decodePackedHunk returns the fields of a single hunk annotation.
func decodePackedHunk(payload []byte) (*packedHunk, error) {
	data, err := unpackAnnotation(payload)
	if err != nil {
		return nil, err
	}
	return decodeCBOR(data)
}

// unpackAnnotation decodes the payload and enforces size limits before and after inflation.
func unpackAnnotation(payload []byte) ([]byte, error) {
	if len(payload) < 2 || len(payload)-1 > base64.RawURLEncoding.EncodedLen(maxAnnotationSize) {
		return nil, errors.New("invalid " + annotationName + " size")
	}
	data, err := base64.RawURLEncoding.Strict().AppendDecode(nil, payload[1:])
	if err != nil {
		return nil, errors.New("invalid " + annotationName + " encoding")
	}
	switch payload[0] {
	case 'b':
	case 'z':
		input := bytes.NewReader(data)
		reader := flate.NewReader(input)
		data, err = io.ReadAll(io.LimitReader(reader, maxAnnotationSize+1))
		reader.Close()
		if err != nil || input.Len() != 0 || len(data) > maxAnnotationSize {
			return nil, errors.New("invalid or oversized compressed " + annotationName)
		}
	default:
		return nil, errors.New("unsupported " + annotationName + " codec")
	}
	return data, nil
}
