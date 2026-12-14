package review

import (
	"bytes"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"
)

// TestCBORGolden checks the encoded field order, integer widths, UTF-8 and optional fields.
func TestCBORGolden(t *testing.T) {
	sample := packedHunk{
		Blocks: []annotation{
			{Open: Kept, Size: 23},
			{Size: 24, Preview: Preview{Brief: "B", Replacement: "𐐀", Focus: "F"}},
			{Size: 256, Open: Uncovered},
		},
		Group:  &Group{Count: 65536, Brief: "A", Replacement: "B", Focus: "C"},
		Review: &packedReview{[32]byte(bytes.Repeat([]byte{0xaf}, 32)), Review{Title: "T", Model: "M", Notice: "N"}},
	}
	golden := "a30083a204010017a40018180161420264f0909080036146a2040200190100" +
		"01a4001a00010000016141026142036143" +
		"02a4005820" + strings.Repeat("af", 32) + "01615402614d03614e"
	data, err := encodeCBOR(sample)
	if err != nil || hex.EncodeToString(data) != golden {
		t.Fatalf("unexpected CBOR encoding %x, %v", data, err)
	}
	h, err := decodeCBOR(data)
	if err != nil || !reflect.DeepEqual(h, &sample) {
		t.Fatalf("incorrectly decoded annotation %+v, %v", h, err)
	}
	for i := range data {
		if _, err := decodeCBOR(data[:i]); err == nil {
			t.Fatalf("accepted a truncated annotation of %d bytes", i)
		}
	}
}

// TestMalformedCBOR rejects invalid field types, duplicate keys, indefinite lengths and resource limit violations.
func TestMalformedCBOR(t *testing.T) {
	for description, encoded := range map[string]string{
		"wrong top-level type": "80",
		"trailing data":        "a000",
		"indefinite map":       "bfff",
		"too many keys":        "b841" + strings.Repeat("0900", 65),
		"duplicate key":        "a20900180901",
		"duplicate nested key": "a109a201010102",
		"string key":           "a1616100",
		"tag in extension":     "a10981c000",
		"indefinite array":     "a1099f01ff",
		"invalid simple value": "a109f800",
		"invalid UTF-8":        "a101a10161ff",
		"invalid extension":    "a10961ff",
		"overflow in length":   "a1095bffffffffffffffff",
		"overflow in array":    "a1009bffffffffffffffff",
		"overflow in count":    "a10081a1001bffffffffffffffff",
		"overflow in reason":   "a10081a2000104190100",
		"negative block size":  "a10081a10020",
		"absent block size":    "a10081a10160",
		"wrong title type":     "a102a1014101",
		"missing digest":       "a102a0",
		"short digest":         "a102a1004100",
		"long digest":          "a102a1005821" + strings.Repeat("00", 33),
		"excessive nesting":    "a109" + strings.Repeat("81", 16) + "01",
	} {
		t.Run(description, func(t *testing.T) {
			data, err := hex.DecodeString(encoded)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decodeCBOR(data); err == nil {
				t.Fatal("malformed annotation accepted")
			}
		})
	}
}

// TestCBOROptionalKeys checks that extensions at the depth limit leave subsequent known fields intact.
func TestCBOROptionalKeys(t *testing.T) {
	// The extension contains a nested map, true, a negative integer, bytes and a float.
	const extension = "a20985a10100f52142fffffa3f800000"
	data, err := hex.DecodeString(extension + "0081a20003026178")
	if err != nil {
		t.Fatal(err)
	}
	h, err := decodeCBOR(data)
	if err != nil || len(h.Blocks) != 1 || h.Blocks[0] != (annotation{Size: 3, Preview: Preview{Replacement: "x"}}) {
		t.Fatalf("extension affected the next field %+v, %v", h, err)
	}
	deep := append([]byte{0xa1, 0x09}, bytes.Repeat([]byte{0x81}, 15)...)
	if _, err := decodeCBOR(append(deep, 0)); err != nil {
		t.Fatalf("valid depth-16 extension rejected: %v", err)
	}
}

// FuzzCBOR checks that untrusted annotation bytes either fail cleanly or yield a readable encoding.
func FuzzCBOR(f *testing.F) {
	f.Add([]byte{0xa0})
	f.Add([]byte{0xa1, 0, 0x81, 0xa1, 0, 1})
	f.Add([]byte{0xa1, 1, 0xa2, 0, 2, 1, 0x61, 'x'})
	f.Add([]byte{0xa1, 2, 0xa1, 0, 0x41, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > maxAnnotationSize {
			return
		}
		h, err := decodeCBOR(data)
		if err != nil {
			return
		}
		encoded, err := encodeCBOR(*h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decodeCBOR(encoded); err != nil {
			t.Fatalf("unreadable re-encoded hunk: %v", err)
		}
	})
}
