# Generating reviews

`crumb` reads a two-way unified diff and writes an
[annotated patch](artifact-format.md) to stdout or a file named with `-o`.
Progress and warnings go to stderr. Run these examples from the CRUMB checkout
after [configuring a model](models.md).

## Choose the input

```sh
mkdir -p bin
go run ./cmd/crumb > bin/working.crumb.diff
go run ./cmd/crumb -staged -o bin/staged.crumb.diff
go run ./cmd/crumb -unstaged -o bin/unstaged.crumb.diff
go run ./cmd/crumb main...HEAD > bin/branch.crumb.diff
go run ./cmd/crumb -diff original.diff > bin/review.crumb.diff
git diff HEAD | go run ./cmd/crumb -diff - > bin/piped.crumb.diff
```

- No input argument compares staged and unstaged changes to tracked files
  against `HEAD`. Untracked files are excluded.
- `-staged` compares the index to `HEAD`. On an unborn branch the comparison
  starts with an empty tree.
- `-unstaged` compares tracked files in the working tree to the index,
  like `git diff`. If you stage a file and then edit it again, only the
  later edits appear. Untracked files are excluded.
- A revision or range goes **after** all flags. `main...HEAD` starts at the
  merge base of `main` and `HEAD`.
- `-diff` reads a file, or stdin with `-`. Passing an existing CRUMB artifact
  uses its original patch as input. Avoid redirecting stdout over the input
  because the shell truncates it before CRUMB starts.

Choose only one input mode. Combined merge diffs are unsupported. An empty diff
produces an empty patch. Binary and mode-only changes remain
file metadata, not code folds.

CRUMB rejects patches with `.env` as an old or new file name before sending
changes to the model or writing a review. The context tool also refuses `.env`
paths. This is a filename check, not a scan for secrets in other files. Inspect
the input before sharing it.

Git commands use the current repository. To work in another repository, build
both commands here, then invoke the resulting executables from that repository:

```sh
go build -o bin/crumb ./cmd/crumb
go build -o bin/crumb-viewer ./cmd/crumb-viewer
```

## Update a review

Use the same output path each time you review a set of changes. Keep the review
file out of the staged changes.

```sh
crumb -staged -o review.crumb.diff
# Edit the code and stage it again.
git add -- src/search.go
crumb -staged -o review.crumb.diff -usage
```

CRUMB reuses matching hunks in the same file, even when earlier edits shift
their line numbers. A grouped preview requires all its hunks to remain together
in the same order. Inside an edited hunk with the same original starting line
and heading, CRUMB matches complete blocks, including those between separate
edits. For example, changing the first and last functions in a new file can
leave the middle function's previews intact. Ambiguous repeated rows or changes
to block boundaries can require reviewing a larger range. CRUMB rechecks saved
code previews against the
[25% saving requirement](folding.md#when-a-preview-is-worth-folding). If a
preview saves space only by dropping comments, the original code reopens
without a model request. A group that fails this check reopens all its hunks
together. The agent checks syntax and bindings against the full current diff.
Nearby rows can appear as context in a request. Removed
changes disappear from the output.

CRUMB reuses folds, deliberate keeps and blocks marked as uncovered. It retries
undecided changes unless the saved review is marked complete. This lets you
resume a review after a provider failure. CRUMB counts the uncovered rows that
remain in the updated patch to produce a fresh coverage notice. A fully reused
review needs no model credentials and reports zero turns with `-usage`. Add
`-llm-log` with a new filename to check which batches ran. Reuse depends on the
patch, so changing models alone does not refresh the previews. Use a new output
path or omit `-o` for a fresh review. `-o -` also writes to stdout. Use `-json`
with stdout only.

CRUMB writes a private temporary file beside the destination and renames it
into place when the review is ready. A fatal error leaves the old review
intact. An empty diff replaces it with an empty file. An existing destination
must be an empty file or a readable patch. CRUMB refuses symlinks, invalid
reviews and `.env` as output paths.

## Control model access

Without a model ID, CRUMB can still
[fold tests and generated records locally](folding.md#local-folds). Other rows
stay open. A patch containing only locally handled files
needs no provider credentials.

For files that need a model, the agent sees paths and
[selected source blocks](folding.md#planning-steps) or numbered diff rows with
hunk headers and nearby context. Recognized
[prompt files](folding.md#prompts-stay-open), test files, dependency manifests
and lockfiles are excluded before building requests or looking up extra source
for the model. The original patch still includes these files. To let it request
text outside the patch, opt in with the actual base commit:

```sh
go run ./cmd/crumb -context-ref "$(git merge-base main HEAD)" \
  main...HEAD > bin/branch.crumb.diff
```

The tool is available for numbered diffs. It reads the original path for a part
in the current batch at that commit, not the working tree. It accepts up to 60
lines per request, truncates long excerpts, and skips binary blobs and files
over 1 MiB. Use this option only with trusted patch paths and a repository you
can share with the provider.

## Speed up a large review

CRUMB uses up to four concurrent workers by default. It groups similar requests
together. Each file stays on one worker so that later batches see its earlier
accepted previews. Output follows patch order. Use `-jobs 1` for a provider
with tight rate limits. Values from 1 to 16 are accepted. Requests already in
flight can incur charges if another worker fails.

By default each model request has one minute to complete. For a slow provider,
use `-request-timeout 5m` or `-request-timeout 0` to wait until completion or
cancellation. The initial WebSocket upgrade still has a five-second deadline.
There is no overall deadline for the whole patch.

## Measure a review

```sh
go run ./cmd/crumb -usage -diff change.diff > bin/review.crumb.diff
```

`-usage` adds one final JSON line to stderr on successful exit. It totals
completed model replies across batches, tools and repairs.
`cached_input_tokens` and `reasoning_tokens` are already included in the input
and output counts. `incomplete` flags missing or invalid usage. `failed` flags
a provider or configuration failure even if CRUMB recovered a usable diff. A
run without a model has zero turns. The [evaluation command](evaluation.md)
consumes these totals. They do not change the saved patch.
`cache_write_tokens`, when reported, are also included in input.

### Log model calls

```sh
mkdir -p bin
go run ./cmd/crumb -staged -llm-log bin/calls.jsonl -usage \
  > bin/review.crumb.diff
jq -s 'group_by(.transport) | map({
  transport: .[0].transport,
  attempts: length,
  wire_bytes: map(.request_bytes) | add,
  cached: map(.usage.cached_input_tokens) | add
})' bin/calls.jsonl
```

Choose a new filename for each run. CRUMB creates a private file with mode
`0600` and refuses to overwrite an existing file. Each completed attempt,
including failed WebSocket attempts and HTTP replays, gets one JSON line in
completion order. Group by worker, batch and turn to follow a conversation.
Each line includes UTC start, elapsed milliseconds, model, effort, transport,
request and reply sizes, a hash of the shared guidance and tools, tool names,
status and per-call usage. The hash identifies reusable configuration. Only
provider usage can establish an actual cache hit. A zero with incomplete
accounting does not establish zero cost.

For a planned batch, `steps` counts candidate blocks and `rows` counts their
source lines. A numbered batch omits `steps` and reports numbered rows. Neither
count guarantees that CRUMB accepted a fold. On authentication failure,
`key_source` identifies the chosen credential source when available, without
the value. See [WebSocket transport](models.md#chat-completions-or-responses)
for how to require a socket.

The default log omits source, headers, endpoint URLs and error bodies. Add
`-llm-log-content` to include request and reply content for debugging. CRUMB
masks literal occurrences of the active bearer token in JSON strings and drops
fields whose names contain the token. The log can still expose private code,
paths, tool results, transformed credentials and other secrets embedded in
source. Protect it like a checkout. CRUMB removes opaque reasoning data from
the log while retaining it in memory for the next turn. A review with no model
attempts produces an empty log.

## Publish from CI

CRUMB's own [CI checks](testing.md#continuous-integration) need no model key.
To publish reviews from your project, first export the patch without a model
key. Make sure the base branch and merge base are available locally.

```sh
git diff --no-ext-diff --no-textconv main...HEAD > change.diff
```

Pass only `change.diff` to a separate job in a clean directory. Use trusted
CRUMB binaries and set the model and API endpoint in trusted CI configuration.
Give only the generation step access to the model key. Never build or run
code from the pull request in that job.

```sh
crumb -key-source env -diff change.diff -o review.crumb.diff
crumb-viewer -html review.crumb.diff > review.html
crumb-viewer -json review.crumb.diff > review.json
```

Publish the `.crumb.diff` for [editor or terminal review](viewers.md) and
the standalone HTML for browser review. All three files include the original
diff. Restrict access as you would to the source code.

For structured output directly from the generator, use `-json` instead of
writing a patch. The viewer reads patches, not JSON. JSON includes the original
rows, any previews, and an optional `notice`. An
[HTTP 401](models.md#resolve-an-http-401) stops generation with a nonzero exit
and no patch. Shell redirection can still create an empty file. Check the exit
status before publishing. Check the notice if CI requires model output. Other
provider errors or incomplete coverage can still produce a usable patch with
visible rows and a successful exit.
