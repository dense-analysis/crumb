package main

import (
	"container/heap"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// bpeTokenizer encodes one input at a time for the pinned LangCache model.
type bpeTokenizer struct {
	alphabet [256]int64           // ByteLevel vocabulary ID for each UTF-8 byte.
	rules    map[[2]int64]bpeRule // Ranked merges between adjacent token IDs.
	special  tokenMatcher         // Reserved tokens extracted before normalization.
	added    tokenMatcher         // Extra tokens matched on normalized text.
	cls      int64                // Classification token at the start of the input.
	sep      int64                // Separator token at the end of the input.
	limit    int                  // Maximum length including both boundary tokens.
}

// tokenizerFile holds the settings used by the verified Redis tokenizer.
type tokenizerFile struct {
	AddedTokens []addedToken `json:"added_tokens"` // Literal tokens that bypass BPE.
	Truncation  struct {
		MaxLength int `json:"max_length"` // Maximum length for a single input.
	} `json:"truncation"` // Right truncation settings.
	Model struct {
		Vocab  map[string]int64 `json:"vocab"`  // IDs for encoded byte sequences.
		Merges [][2]string      `json:"merges"` // Token pairs in priority order.
	} `json:"model"` // Byte pair encoding vocabulary.
}

// addedToken describes a literal token and the whitespace it consumes.
type addedToken struct {
	ID         int64  `json:"id"`         // Model input ID.
	Content    string `json:"content"`    // Exact matched text.
	Normalized bool   `json:"normalized"` // Whether to match after NFC normalization.
	LStrip     bool   `json:"lstrip"`     // Whether to consume preceding whitespace.
}

// loadTokenizer builds the ByteLevel merge table from a verified tokenizer.json.
func loadTokenizer(path string) (*bpeTokenizer, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var config tokenizerFile
	if err := json.Unmarshal(raw, &config); err != nil {
		return nil, err
	}
	t := &bpeTokenizer{
		limit:   config.Truncation.MaxLength,
		special: newTokenMatcher(config.AddedTokens, false),
		added:   newTokenMatcher(config.AddedTokens, true),
		rules:   make(map[[2]int64]bpeRule, len(config.Model.Merges)),
	}
	cls, hasCLS := t.special.tokens["[CLS]"]
	sep, hasSEP := t.special.tokens["[SEP]"]
	if !hasCLS || !hasSEP || t.limit < 2 || len(config.Model.Vocab) == 0 {
		return nil, errors.New("incomplete LangCache tokenizer")
	}
	t.cls, t.sep = cls.ID, sep.ID
	t.alphabet = byteAlphabet(config.Model.Vocab)
	if err := t.loadRules(config); err != nil {
		return nil, err
	}
	return t, nil
}

// loadRules resolves both input symbols and the result of each ranked merge to token IDs.
func (t *bpeTokenizer) loadRules(config tokenizerFile) error {
	for rank, pair := range config.Model.Merges {
		left, okLeft := config.Model.Vocab[pair[0]]
		right, okRight := config.Model.Vocab[pair[1]]
		id, okMerged := config.Model.Vocab[pair[0]+pair[1]]
		if !okLeft || !okRight || !okMerged {
			return fmt.Errorf("missing vocabulary entry for merge %d", rank)
		}
		t.rules[[2]int64{left, right}] = bpeRule{rank, id}
	}
	return nil
}

// byteAlphabet maps bytes to the printable symbols used by the ByteLevel vocabulary.
func byteAlphabet(vocab map[string]int64) [256]int64 {
	var result [256]int64
	next := rune(256)
	for i := range result {
		r := rune(i)
		if r < '!' || r > '~' && r < '¡' || r == '\u00ad' {
			r = next
			next++
		}
		result[i] = vocab[string(r)]
	}
	return result
}

// tokenMatcher recognizes the leftmost longest literal in a set of added tokens.
type tokenMatcher struct {
	pattern *regexp.Regexp        // Quoted alternatives, nil for an empty set.
	tokens  map[string]addedToken // IDs and whitespace rules by matched literal.
}

// newTokenMatcher collects the literals to extract at one normalization stage.
func newTokenMatcher(tokens []addedToken, normalized bool) tokenMatcher {
	m := tokenMatcher{tokens: make(map[string]addedToken)}
	var literals []string
	for _, token := range tokens {
		if token.Normalized == normalized && token.Content != "" {
			m.tokens[token.Content] = token
			literals = append(literals, regexp.QuoteMeta(token.Content))
		}
	}
	if len(literals) > 0 {
		m.pattern = regexp.MustCompile(strings.Join(literals, "|"))
		m.pattern.Longest()
	}
	return m
}

// split yields each text span and its following literal ID, using -1 for a trailing span.
func (m tokenMatcher) split(text string) iter.Seq2[string, int64] {
	return func(yield func(string, int64) bool) {
		for m.pattern != nil {
			match := m.pattern.FindStringIndex(text)
			if match == nil {
				break
			}
			token := m.tokens[text[match[0]:match[1]]]
			before := text[:match[0]]
			if token.LStrip {
				before = strings.TrimRightFunc(before, unicode.IsSpace)
			}
			if !yield(before, token.ID) {
				return
			}
			text = text[match[1]:]
		}
		if text != "" {
			yield(text, -1)
		}
	}
}

// encode returns right-truncated token IDs framed by the model's CLS and SEP tokens.
func (t *bpeTokenizer) encode(text string) []int64 {
	ids := []int64{t.cls}
	for before, special := range t.special.split(text) {
		ids = t.appendText(ids, before)
		if special >= 0 {
			ids = append(ids, special)
		}
		if len(ids) >= t.limit-1 {
			break
		}
	}
	return append(ids[:min(len(ids), t.limit-1)], t.sep)
}

// appendText encodes normalized literals and ByteLevel words up to the truncation boundary.
func (t *bpeTokenizer) appendText(ids []int64, text string) []int64 {
	for plain, added := range t.added.split(norm.NFC.String(text)) {
		for plain != "" && len(ids) < t.limit-1 {
			word := byteLevelWord(plain)
			ids = t.appendWord(ids, word)
			plain = plain[len(word):]
		}
		if added >= 0 {
			ids = append(ids, added)
		}
		if len(ids) >= t.limit-1 {
			break
		}
	}
	return ids
}

// ByteLevel separates contractions, letters, numbers and punctuation with optional leading spaces.
var byteLevelPattern = regexp.MustCompile(`^(?:'s|'t|'re|'ve|'m|'ll|'d| ?\pL+| ?\pN+| ?[^\pL\pN\pZ\t-\r\x{85}]+)`)

// byteLevelWord leaves the last space of an interior whitespace run for the following word.
func byteLevelWord(text string) string {
	if word := byteLevelPattern.FindString(text); word != "" {
		return word
	}
	end := strings.IndexFunc(text, func(r rune) bool { return !unicode.IsSpace(r) })
	if end < 0 {
		return text
	}
	_, size := utf8.DecodeLastRuneInString(text[:end])
	if end > size {
		end -= size
	}
	return text[:end]
}

// bpeRule joins a pair of vocabulary entries into one token.
type bpeRule struct {
	rank int   // Lower ranks take priority.
	id   int64 // Vocabulary ID of the merged pair.
}

// bpeSymbol links the surviving symbols of a word by their original byte positions.
type bpeSymbol struct {
	id   int64 // Current vocabulary ID.
	prev int   // Previous live symbol or -1.
	next int   // Next live symbol or -1.
}

// bpeMerge is a proposed merge whose neighbors may change before it runs.
type bpeMerge struct {
	rank int // Priority of the original rule.
	at   int // Position of the left symbol.
}

// mergeQueue orders candidates by rank and then by their leftmost position.
type mergeQueue []bpeMerge

// Len returns the number of pending merges.
func (q mergeQueue) Len() int { return len(q) }

// Less reports whether candidate i takes precedence over candidate j.
func (q mergeQueue) Less(i, j int) bool {
	return q[i].rank < q[j].rank || q[i].rank == q[j].rank && q[i].at < q[j].at
}

// Swap exchanges two heap positions.
func (q mergeQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }

// Push adds a merge at the end of the heap.
func (q *mergeQueue) Push(v any) { *q = append(*q, v.(bpeMerge)) }

// Pop removes and returns the final heap element.
func (q *mergeQueue) Pop() any {
	last := len(*q) - 1
	v := (*q)[last]
	*q = (*q)[:last]
	return v
}

// appendWord appends the surviving tokens of one ByteLevel word up to the truncation boundary.
func (t *bpeTokenizer) appendWord(ids []int64, word string) []int64 {
	if len(word) == 1 {
		return append(ids, t.alphabet[word[0]])
	}
	symbols := make([]bpeSymbol, len(word))
	for i := range symbols {
		symbols[i] = bpeSymbol{t.alphabet[word[i]], i - 1, i + 1}
	}
	symbols[len(word)-1].next = -1
	t.mergeSymbols(symbols)
	for i := 0; i >= 0 && len(ids) < t.limit-1; i = symbols[i].next {
		ids = append(ids, symbols[i].id)
	}
	return ids
}

// mergeSymbols joins neighboring tokens by priority and rechecks only pairs affected by a merge.
func (t *bpeTokenizer) mergeSymbols(symbols []bpeSymbol) {
	var queue mergeQueue
	schedule := func(i int) {
		if rule, ok := t.ruleAt(symbols, i); ok {
			heap.Push(&queue, bpeMerge{rule.rank, i})
		}
	}
	for i := range symbols {
		schedule(i)
	}
	for len(queue) > 0 {
		merge := heap.Pop(&queue).(bpeMerge)
		i := merge.at
		rule, ok := t.ruleAt(symbols, i)
		if !ok || rule.rank != merge.rank {
			continue
		}
		j := symbols[i].next
		symbols[i].id, symbols[i].next = rule.id, symbols[j].next
		symbols[j].next = -1
		if next := symbols[i].next; next >= 0 {
			symbols[next].prev = i
		}
		schedule(symbols[i].prev)
		schedule(i)
	}
}

// ruleAt returns the merge rule for the current pair at i, ignoring removed symbols.
func (t *bpeTokenizer) ruleAt(symbols []bpeSymbol, i int) (bpeRule, bool) {
	if i < 0 || symbols[i].next < 0 {
		return bpeRule{}, false
	}
	pair := [2]int64{symbols[i].id, symbols[symbols[i].next].id}
	rule, ok := t.rules[pair]
	return rule, ok
}
