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

Git reviews include the entire checkout even when run from a subdirectory
with `diff.relative` enabled. To work in another repository, build
both commands here, then invoke the resulting executables from that repository:

```sh
go build -o bin/crumb ./cmd/crumb
go build -o bin/crumb-viewer ./cmd/crumb-viewer
```

## Update a review

Repeat the same input selection. CRUMB shares cached previews across
stdout, JSON, named outputs and the [agent plugins](plugins.md). Keep
exported files out of the staged changes.

```sh
crumb -staged > first.crumb.diff
# Edit the code and stage it again.
git add -- src/search.go
crumb -staged -usage -o updated.crumb.diff
crumb -staged -usage -json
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
patch, so changing models alone does not refresh the previews. Use
`-no-cache` for a fresh review that leaves the cache untouched.
`-o -` writes to stdout. Use `-json` with stdout only.

Each checkout and branch has separate entries for working, staged,
unstaged and each exact comparison, such as `origin/main...origin/pr-42`.
A detached HEAD uses its commit ID. A file passed to `-diff` gets an entry
by absolute path. Piped diffs share one entry per working directory.
Both forms of `-diff` also distinguish `-context-ref`. Use separate input
files to alternate between independent streams. An empty diff clears the
previews for its selection.

CRUMB writes a private temporary file beside the destination and renames it
into place when the review is ready. If another process replaces the file
during generation, CRUMB stops and asks you to retry. A fatal error leaves
the old review intact. An empty diff replaces it with an empty file.
The CLI replaces an existing regular file at `-o` without reading its
contents. Choose a disposable output path. CRUMB refuses symlinks and
`.env` as output paths. If the managed cache is inaccessible, stdout
and named exports still work.

## Manage cached reviews

Reviews include the full original patch, even for files excluded from
model requests. Only cache changes you can store locally. Run
`crumb cache` to see the current paths, settings, file counts and bytes.

| Platform | Default review directory |
| --- | --- |
| Linux | `~/.cache/crumb/reviews` |
| macOS | `~/Library/Caches/crumb/reviews` |
| Windows | `%LocalAppData%\crumb\reviews` |

```sh
crumb -no-cache -staged          # Skip reads and writes for one review
crumb cache status               # Same as crumb cache
crumb cache disable              # Stop reuse and automatic storage
crumb cache enable               # Resume using existing reviews
crumb cache limit 512            # Set MiB per directory and prune now
crumb cache dir /private/cache   # Use /private/cache/crumb/reviews
crumb cache dir default          # Restore the platform default
crumb cache prune                # Apply age and size limits now
crumb cache clear                # Delete managed patches and pages
```

The size limit defaults to 256 MiB per directory. Each save prunes
generated files in that directory after 30 days since their last save,
then removes the oldest files to meet the limit. The new review and a
page's source patch can exceed the limit. Switching directories leaves
the old files in place. Clear them before switching if needed.

Management commands cover the selected user cache across repositories
and the current checkout's `.git/crumb` pages. Other checkouts keep
their own pages. Cleanup leaves settings and ordinary named exports
alone. Reserve the managed directories for CRUMB.

Settings persist in `crumb/cache.json` under `~/.config` on Linux,
`~/Library/Application Support` on macOS and `%AppData%` on Windows.
Linux uses fixed home-relative paths so the same choices work when
agents filter `XDG_CONFIG_HOME` or `XDG_CACHE_HOME`.

## Control model access

Without a model ID, CRUMB can still fold
[dependency changes](folding.md#dependency-changes),
[tests and generated records](folding.md#local-folds) locally. Other rows
stay open. A patch containing only locally handled files needs no provider
credentials and reports zero model turns and tokens with `-usage`.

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
