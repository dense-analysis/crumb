# Folding code and prose

A fold is a proposed reading of a change, not a verdict. It starts collapsed in
the [viewers](viewers.md). Expand it to inspect the actual additions,
deletions, and any intervening context. Unchanged lines at
the edges stay visible.

## Code in context

The agent follows the data through a change. Each meaningful transformation
gets an independently expandable fold, including its error handling. It can
invent a descriptive call, but should preserve the inputs, outputs, and
decisions that matter to a reader. In the
[search example](../cmd/crumb/testdata/search.crumb.diff), the first fold
produces `term` and the next consumes it:

```tsx
const [query, setQuery, term] = useDeferredSearchTerm();
const rows = useMemoizedNameFilter(projects, term);
```

The unchanged component still gets `query`, `setQuery`, and `rows`. Expanding
one fold doesn't expand the other. In the
[Go reference](../examples/ground-truth/b-steps.crumb.diff), separate folds
marshal the hunk and compress it only when smaller. Both keep the same `data`
binding.

```go
data, err := marshalBoundedCBOR(h, maxAnnotationSize)
if err != nil { return nil, err }
data, codec, err := e.deflateIfSmaller(data, 96)
if err != nil { return nil, err }
```

### Planning steps

For new Go, JavaScript, TypeScript, Python and Rust files, CRUMB looks for
complete operations inside functions. It can also recognize a whole function
inserted between unchanged lines when `-context-ref` is off. An accumulator,
its loop and a following sort can form one step. Short final returns and
signatures stay open. The planner uses syntax and adjacency, so it can miss a
dependency across a blank line or group independent statements.

CRUMB sends the selected blocks in batches of up to 24. Each block has an ID.
When CRUMB can infer a call site, it asks only for a helper name. For example,
given `mergeOverlappingWindows`, it builds
`merged := mergeOverlappingWindows(valid)` locally. In Go it can also
reconstruct receiver calls, multiple results, numeric bounds and conventional
error returns. The planner keeps standalone deferred calls, goroutine launches
and recognized process exits open. In other supported languages it looks for
single assignments and preceding local names. Inferred arguments can miss a
captured variable or an indirect side effect.

More complex blocks get a separate request for short code replacements. This
can cost an extra call, but keeps simple operations in the naming batch. Mixed
edits and hunks without a usable plan use the
[numbered diff](#coverage-and-repairs).

Each planned batch gets one turn without tools. Missing or duplicate IDs,
invalid syntax and insufficient savings leave the original source visible.
Complete entries before an interrupted JSON string can still fold. For a Go
replacement supplied as code, CRUMB checks for a call and rejects unfamiliar
variable names. This check permits invented helper names and conventional error
handling. CRUMB also rejects names that fit a different block more closely and
names repeated at least four times in one request. This can leave a useful
synonym open and cannot verify the meaning of an accepted name. Expanding a
fold always shows the original rows.

### When a preview is worth folding

A code preview must save at least **25% of non-whitespace code characters**.
For 100 characters, 75 qualifies and 76 stays open. CRUMB counts Unicode
characters on the new side, or the old side for a deletion. It trims visible
edge context first and never counts both versions of an edit. Groups use the
combined size of their changed cores.

CRUMB excludes recognized comments from the source size and counts every
non-whitespace character in the preview. For example, copying the
[`details` struct](../cmd/crumb-eval/testdata/details-reference.crumb.diff)
with its field comments removed saves no code. CRUMB leaves that declaration
open and folds the neighboring function. The implementation inside a
[class with methods](../examples/languages/python.crumb.diff)
can also shrink substantially.

The scanner recognizes `//` and `/* … */` comments in Go and common C-style
languages, and `#` comments in Python and Ruby. It handles quoted strings and
Go raw strings, but incomplete fragments and language-specific syntax can make
a comment ambiguous. Other languages use the full non-whitespace source size.

The rule measures length only. It cannot tell whether a preview achieves its
savings by omitting an important field or condition. Expand the fold to check.
Planned Markdown briefs also have to save 25%.

### What gets checked

- CRUMB splices a proposed replacement into its surrounding source and parses
  the result. Go uses the Go parser, `.json` uses the JSON parser, and other
  recognized languages use the bundled Tree-sitter grammars.
- For local Git comparisons, matching Git blobs up to 1 MiB provide context
  outside the hunk. If the working-tree version isn't stored in Git, CRUMB can
  reconstruct it from the matching old blob and patch. This local check is
  distinct from giving the model
  [access to source excerpts](generating-reviews.md#control-model-access).
- For a partial patch, CRUMB tries the hunk itself and, for some languages, a
  surrounding function or declaration. This checks the excerpt, not an unseen
  file. Without a parser or sufficient context, the
  original rows remain visible.
- The agent gets recent accepted previews from the same file. Numbered parts
  also include nearby diff rows. CRUMB checks shared Go declarations and common
  JavaScript, TypeScript, JSX, TSX, and Python assignments, including
  destructuring. It indexes a matching new Git snapshot directly so references
  outside the diff can count. With only patch fragments, it links uses across
  hunks when a name has a single top-level declaration. If a fold hides an
  output used elsewhere in the parsed source, the numbered workflow can request
  a repair with the missing name.

For example, when another fold uses `maxAnnotationSize`,
`strictCBORDecoder(16, 1 << 20, 64)` alone hides a dependency.
A better preview is:

```go
const maxAnnotationSize = 1 << 20
var packedDecoder = strictCBORDecoder(16, maxAnnotationSize, 64)
```

These checks are not type checking or proof of equivalent behavior. Name
tracking is limited to the available source and recognized declaration
patterns, not every language, import, or scope. Stand-in
functions need not exist.

## Prompts stay open

Read changes to agent instructions in full. CRUMB never folds a recognized
prompt file, even when it also matches a local test or generated file rule. The
generator excludes it from model requests and context lookups. A prompt-only
patch takes zero model turns.

CRUMB checks both paths of a rename at any directory depth. Matching ignores
case and accepts either path separator. When you open or update a saved review,
CRUMB validates any annotations and shows the original prompt rows in place of
individual or grouped previews. You can still collapse a whole file in the
browser after reviewing it.

**Project instructions**

- [Codex](https://developers.openai.com/codex/guides/agents-md/)
  `AGENTS.md` and `AGENTS.override.md`
- [Claude Code](https://code.claude.com/docs/en/memory)
  `CLAUDE.md` and `CLAUDE.local.md`
- [Gemini CLI](https://geminicli.com/docs/cli/gemini-md/) `GEMINI.md`
- [Copilot](https://docs.github.com/en/copilot/how-tos/copilot-on-github/customize-copilot/add-custom-instructions/add-repository-instructions)
  `.github/copilot-instructions.md` and `*.instructions.md`

**Skills and agents**

- [Claude skills](https://code.claude.com/docs/en/skills) `SKILL.md`
- [Codex agents](https://developers.openai.com/codex/subagents/)
  `.codex/agents/*.toml`
- [VS Code](https://code.visualstudio.com/docs/agents/reference/custom-agent-file-reference)
  `*.agent.md` and `*.chatmode.md`
- [OpenCode](https://opencode.ai/docs/agents/) `.opencode/agents/`

**Rules and commands**

- [Cursor](https://cursor.com/docs/context/rules) `.cursor/rules/*.mdc`
- [Cline](https://docs.cline.bot/customization/cline-rules)
  `.clinerules`, `.cursorrules` and `.windsurfrules`
- [Kiro](https://kiro.dev/docs/steering/) `.kiro/steering/`
- [Gemini commands](https://geminicli.com/docs/cli/custom-commands/)
  `.gemini/commands/*.toml`

**Prompt templates**

- [GitHub](https://docs.github.com/en/copilot/concepts/prompting-and-context/prompt-files)
  `*.prompt.md`
- [Dotprompt](https://genkit.dev/docs/go/dotprompt/) `*.prompt`
- [Prompty](https://github.com/microsoft/prompty) `*.prompty`
- [POML](https://microsoft.github.io/poml/latest/language/basic/) `*.poml`

The [matcher](../internal/review/prompt.go) also recognizes dedicated `prompt/`
and `prompts/` directories and filenames containing the separate word `prompt`
or `prompts`, such as `system_prompt.txt` and `review.prompt.yml`. This is a
path check. A guide about prompts can match, and an instruction embedded in an
ordinary source file can go undetected. Keep prompts in clearly named files
like CRUMB's [generator prompts](../cmd/crumb/prompts.go) and
[judge prompts](../cmd/crumb-eval/prompts.go).

## Local folds

CRUMB keeps recognized test files out of model requests and context lookups. It
finds case boundaries with the Go parser or a bundled syntax tree. Each
sufficiently large case becomes one expandable signature, such as
`func TestMerge(t *testing.T) { /* … */ }`. Helpers, fixtures and short cases
stay visible. A small edit inside a large test still has to satisfy the size
rule on the changed rows. For Git comparisons CRUMB can match a partial change
to a test in the corresponding blob.

Names such as `*_test.go`, `test_*.py`, `*.test.ts`, `*.spec.js` and
`*Test.java` and directories such as `tests/`, `__tests__/`, `spec/`,
`fixtures/` and `testdata/` select local handling. Recognized cases include
[Go tests, benchmarks, fuzz targets and examples](https://pkg.go.dev/testing),
[Python test functions](https://docs.pytest.org/en/stable/explanation/goodpractices.html),
[Jest-style callbacks](https://jestjs.io/docs/api), annotated methods and
[Rust tests](https://doc.rust-lang.org/reference/attributes/testing.html). A
Rust patch containing a test attribute keeps the whole file local. This can
leave production functions in a mixed file open. Unrecognized syntax in a test
file stays open. Nonstandard test filenames can bypass detection.

Other local decisions also save model calls.

- Dependency files such as `package.json`, `go.mod`, `go.sum`, `Cargo.toml`,
  `pyproject.toml`, `requirements*.txt`, common package-manager lockfiles and
  `*.lock` stay open. The same applies to selected configuration files such as
  `.codex/config.toml`, `.golangci.yml` and `.golangci.yaml`. CRUMB checks both
  paths of a rename before loading syntax blobs or model context. Git still
  supplies the patch rows.
- Go excerpts containing only imports and record declarations stay open. A new
  Go file can also contain functions if every body has at most 48
  non-whitespace characters. CRUMB leaves those files open without calling a
  model. This shortcut excludes edits to existing functions. Code hunks without
  usable syntax context also stay open.
- Nested `.crumb.diff` artifacts and CRUMB's `evals/**/history.jsonl` are
  handled locally, even when renamed. Complete recognized records can fold to
  file and preview counts or review and failure
  counts. Unrecognized fragments stay visible.

To read a patch with everything open, pass an ordinary unified diff directly to
[`crumb-viewer`](viewers.md).

## Documentation

Markdown, MDX, reStructuredText, AsciiDoc, plain text, and extensionless
`README`, `CHANGELOG`, `LICENSE`, and `COPYING` files use short prose briefs.
They should read in place. For example, use “Search ignores case and outer
spaces” rather than “Explains search behavior.”

For new Markdown files, CRUMB plans paragraphs and list items separately and
leaves headings and fenced examples visible. Paragraphs under 75 non-whitespace
characters stay open unless a short caption goes with a table. A file with no
candidates needs no model request. CRUMB restores missing list markers and
rejects some mismatched paragraphs and unsupported claims about flags, numbers
or defaults. For Markdown generally, CRUMB checks common heading, list, and
quote markers, rejects a heading combined with a paragraph, and avoids folding
fence delimiters into prose. These checks are line-based, not a complete
Markdown parser. Voice, tense, and how a fragment fits a
sentence still depend on the model.

## Coverage and repairs

For numbered diffs, the first request includes all numbered rows in the batch.
The agent can submit a draft directly or call `check_coverage`. A passing check
ends the batch immediately. Compatible gateways can still request a second view
of a range. Missing or invalid ranges can trigger repairs for up to six total
turns per batch. Repeating the same rejected draft with identical feedback or
making two successive repairs without increasing folded coverage ends the loop
early and retains the best accepted blocks. Each part is a consecutive slice of
at most 64 hunk rows. For Go and the scripts with name tracking, the agent
prefers to split at top-level syntax boundaries. It can still split long
declarations. Several consecutive whole hunks in one file and batch can share a
single preview if the group passes validation.

The agent can mark a range with `"keep":true` to leave connecting code,
headings or concise declarations visible. The coverage checker also leaves the
original code visible when a preview saves too little. Both are excluded from
repair requests. For substantial parts, CRUMB targets 85% coverage of the
remaining changed rows and flags long uncovered runs. Valid parts survive a
repair of another part. A retry can also leave a previously accepted block in
place by keeping its boundaries. The generator reports unplanned gaps in
coverage. Expanding the review always uses the original patch rows, not
reconstructed code from a preview.
