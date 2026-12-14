package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const smallTokenizer = `{
  "truncation": {"max_length": 8},
  "added_tokens": [
    {"content": "  ", "id": 20, "normalized": true},
    {"content": "   ", "id": 21, "normalized": true},
    {"content": "[CLS]", "id": 22},
    {"content": "[SEP]", "id": 23},
    {"content": "[MASK]", "id": 24, "lstrip": true}
  ],
  "model": {
    "vocab": {
      "a": 1, "b": 2, "c": 3, "aa": 4, "ab": 5, "bc": 6,
      "Ġ": 7, "Ġa": 8, "Ã": 9, "©": 10, "Ã©": 11, "Ċ": 12,
      "bbc": 13, "bca": 14
    },
    "merges": [
      ["b", "c"], ["a", "b"], ["a", "a"], ["Ġ", "a"],
      ["Ã", "©"], ["b", "bc"], ["bc", "a"]
    ]
  }
}`

// TestBytePairEncoding checks ranked merges, literal tokens and the model's sequence boundaries.
func TestBytePairEncoding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokenizer.json")
	if err := os.WriteFile(path, []byte(smallTokenizer), 0600); err != nil {
		t.Fatal(err)
	}
	encoder, err := loadTokenizer(path)
	if err != nil {
		t.Fatal(err)
	}

	// Each expected sequence includes the classification and separator tokens.
	for _, tc := range []struct {
		text string  // Input before normalization.
		want []int64 // Expected token IDs.
	}{
		{"", []int64{22, 23}},
		{"a", []int64{22, 1, 23}},
		{"abc", []int64{22, 1, 6, 23}},
		{"aaa", []int64{22, 4, 1, 23}},
		{"bbca", []int64{22, 13, 1, 23}},
		{"bca", []int64{22, 14, 23}},
		{"a\n a", []int64{22, 1, 12, 8, 23}},
		{"a     a", []int64{22, 1, 21, 20, 1, 23}},
		{"a  \t[MASK][SEP]", []int64{22, 1, 24, 23, 23}},
		{"é", []int64{22, 11, 23}},
		{"e\u0301", []int64{22, 11, 23}},
		{strings.Repeat("a", 50_000), []int64{22, 4, 4, 4, 4, 4, 4, 23}},
		{strings.Repeat("[CLS]", 10), []int64{22, 22, 22, 22, 22, 22, 22, 23}},
	} {
		if got := encoder.encode(tc.text); !slices.Equal(got, tc.want) {
			t.Errorf("encode(%.60q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}

// TestByteLevelWords checks whitespace, contractions and Unicode character boundaries before merging.
func TestByteLevelWords(t *testing.T) {
	words := []string{
		"It", "'s", " likely", " they", "'ll", " retry", " 123", "x", "...",
		"\r\n", " 日本語", "！", "\u00a0", "a", "\t", "\t", "b", "  \n",
	}
	text := strings.Join(words, "")
	for _, word := range words {
		got := byteLevelWord(text)
		if got != word {
			t.Fatalf("next word in %q = %q, want %q", text, got, word)
		}
		text = text[len(got):]
	}
}

// TestMalformedTokenizer rejects merge rules whose output is missing from the vocabulary.
func TestMalformedTokenizer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokenizer.json")
	invalid := strings.Replace(smallTokenizer, `"aa": 4`, `"ax": 4`, 1)
	if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadTokenizer(path); err == nil {
		t.Fatal("accepted unresolved merge")
	}
}

// TestLangCacheTokenIDs checks the pinned model's vocabulary and input length on demand.
func TestLangCacheTokenIDs(t *testing.T) {
	if os.Getenv("CRUMB_TEST_ONNX") != "1" {
		t.Skip("set CRUMB_TEST_ONNX=1 to use the verified Redis tokenizer")
	}
	m, err := newEmbeddings()
	if err != nil {
		t.Fatal(err)
	}
	if err := tokenizer.load(t.Context(), m.dir, modelBase); err != nil {
		t.Fatal(err)
	}
	encoder, err := loadTokenizer(filepath.Join(m.dir, tokenizer.name))
	if err != nil {
		t.Fatal(err)
	}
	ids := encoder.encode("Hello world!\nis not ready  e\u0301  [MASK]")
	want := []int64{50281, 12092, 1533, 2, 187, 261, 417, 4704, 50276, 860, 50284, 50282}
	if !slices.Equal(ids, want) {
		t.Fatalf("got %v, want %v", ids, want)
	}
	ids = encoder.encode(strings.Repeat(" the", 9000))
	if len(ids) != 8192 || ids[8190] != 253 || ids[8191] != 50282 {
		t.Fatalf("incorrect truncation at length %d", len(ids))
	}
}
