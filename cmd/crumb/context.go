package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/dense-analysis/crumb/internal/review"
)

var contextTool = json.RawMessage(`{
  "type": "function",
  "function": {
    "name": "read_context",
    "description": "Read a bounded range of original file lines at the supplied base revision. Use a part ID from the current batch and 1-based original line numbers.",
    "parameters": {
      "type": "object",
      "properties": {
        "part": {
          "type": "integer"
        },
        "start": {
          "type": "integer"
        },
        "end": {
          "type": "integer"
        }
      },
      "required": ["part", "start", "end"],
      "additionalProperties": false
    }
  }
}`)

// toolCall carries a function invocation from a chat completion.
type toolCall struct {
	ID   string `json:"id"`   // Provider ID linking the call to its result.
	Type string `json:"type"` // Tool kind, expected to be "function".
	// Operation and encoded arguments supplied by the model.
	Function struct {
		Name      string `json:"name"`      // Tool name used for dispatch.
		Arguments string `json:"arguments"` // JSON argument object encoded as a string.
	} `json:"function"`
}

// readContext returns a bounded source excerpt from the pinned commit or a tool diagnostic.
func readContext(ctx context.Context, ref string, parts []part, call toolCall) string {
	var args contextRange
	if !args.parse(call, len(parts)) {
		return "Invalid context request. Use a part ID and a range of up to 60 source lines."
	}
	p := parts[args.Part-1]
	path := p.oldPath
	if isDotenv(path) {
		return "Context is unavailable for .env files."
	}
	file := review.File{OldPath: path, NewPath: p.Path}
	if file.IsPrompt() || metadataFile(path) || metadataFile(p.Path) || testFile(path) || recordFile(path) {
		return "Context is unavailable for locally handled files."
	}
	if path == "" {
		return "This file has no original version."
	}
	return args.read(ctx, ref, path)
}

// contextRange identifies a bounded excerpt of a part's original source.
type contextRange struct {
	Part  int // One-based part ID selecting the original path.
	Start int // First original source line, numbered from one.
	End   int // Last original source line, inclusive.
}

// parse checks a context tool call and restricts it to the current batch and at most 60 lines.
func (args *contextRange) parse(call toolCall, parts int) bool {
	if call.Type != "function" || call.Function.Name != "read_context" {
		return false
	}
	if err := json.Unmarshal([]byte(call.Function.Arguments), args); err != nil {
		return false
	}
	return args.Part >= 1 && args.Part <= parts && args.Start >= 1 && args.End >= args.Start && args.End-args.Start < 60
}

// read retrieves the original text at the pinned revision or a bounded failure message.
func (args contextRange) read(ctx context.Context, ref, path string) string {
	// The model selects a part, never a path or revision. Git returns the
	// committed blob without following links into the working tree.
	object := ref + ":" + path
	size, err := gitOutput(ctx, "cat-file", "-s", object)
	if err != nil {
		return "Original file unavailable at the context revision."
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(size)))
	if err != nil || n > 1<<20 {
		return "Original file exceeds the context tool's size limit."
	}
	data, err := gitOutput(ctx, "cat-file", "blob", object)
	if err != nil || bytes.IndexByte(data, 0) >= 0 {
		return "Original file is unavailable as text."
	}
	return args.excerpt(data)
}

// excerpt returns numbered lines within the requested range and the tool's response budget.
func (args contextRange) excerpt(data []byte) string {
	var result strings.Builder
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for line := 1; line <= args.End && scanner.Scan(); line++ {
		if line >= args.Start {
			if result.Len()+len(scanner.Bytes()) > 6000 {
				result.WriteString("[context truncated]\n")
				break
			}
			result.WriteString(strconv.Itoa(line))
			result.WriteString(" ")
			result.Write(scanner.Bytes())
			result.WriteByte('\n')
		}
	}
	if result.Len() == 0 {
		return "No lines available in the requested range."
	}
	return result.String()
}
