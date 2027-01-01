# Testing CRUMB

Run from the project root. The normal suite needs no model key or network once
Go dependencies are installed.

```sh
go test ./...
go test -race ./...
golangci-lint run ./...
```

The tests use local model replies and temporary Git repositories. With Git and
GNU patch installed, the artifact tests also check that ordinary patch readers
accept annotated hunks.

To check the browser viewer's folding, search and saved state, run
`node --test internal/viewer/review.test.js` with an ECMAScript 2024 runtime
such as Node.js 22. No npm packages are needed.

## Continuous integration

[GitHub Actions](../.github/workflows/ci.yml) checks pull requests and pushes
to `main`. It verifies Go modules, runs the race detector, tests the browser
viewer and runs `golangci-lint` and `govulncheck`. The tests use local replies.
CI needs no model keys and runs no live evaluations.
The [release workflow](releases.md#publish-a-release) runs the same checks
on the tagged commit before publishing packages.

The tests and lint job caches Go modules and build outputs. A second job
starts with empty Go caches and builds the compact release and evaluator.
The agent tests use that job's `crumb`, `crumb-viewer` and shared grammars.
The regular Go suite exercises the standalone binaries. The
[release package tests](releases.md#test-release-packaging) check offline
generation and HTML export through the installed command links.

## Test the agent plugins

The regular Go suite checks the first tool call without running an agent.
It uses temporary Git repositories to check branch names, commit IDs,
ranges, viewer options and requests that need interpretation. It also
checks that a test-only commit can finish in one `generate` call.

```sh
go test ./cmd/crumb -run 'Test(Review|PluginRequest)'
```

CI caches npm downloads using [the lockfile](../integration/package-lock.json)
as the cache key. Each run uses `npm ci` to verify the pinned Linux x64
builds of Claude Code, Codex and OpenCode against their SHA-512 hashes.
Package install scripts are disabled.

The agents run in parallel with temporary homes and Git repositories.
A local Go server simulates the model by streaming tool calls and a fixed
preview through the Messages and Responses APIs. No account or paid
inference is needed. The Codex fixture allows only local Git transfers
and routes external HTTPS requests to the stub, which rejects them.
This keeps background catalog downloads out of the temporary home
while exercising the local marketplace and CRUMB plugin.

With the three CLIs on your `PATH`, run the same tests locally.

```sh
go run ./tools/build -eval
PATH="$PWD/bin/release:$PATH" CRUMB_TEST_AGENTS=1 \
  go test -race -count=1 -v ./integration
```

Use `-run TestClaudeCode`, `-run TestCodex` or `-run TestOpenCode` to run
one CLI. An enabled test fails if its executable is missing. Without
`CRUMB_TEST_AGENTS=1`, the Go suite skips the external agents.

Claude Code and Codex load the [review skill](plugins.md#review-changes).
OpenCode's headless runner takes a plain request. All three must discover
the tools, pass the staged change to the local model, cache its preview
outside the working tree and serve the original patch byte for byte in
the web viewer. The Codex fixture forwards `my staged changes` to CRUMB
for local selection. Codex tests cover automatic viewer selection and explicit
web and offline requests. They check the embedded viewer, preview and
source after Codex exits. Model quality, desktop browser navigation and
interactive keys need separate checks.

`TestAgentHandoff` runs Claude Code, Codex and OpenCode in sequence with a
shared checkout, a temporary home and a custom `XDG_CACHE_HOME`. Codex and
OpenCode must reopen Claude Code's saved review without requesting new
previews. `TestConfiguredCache` repeats the handoff with the cache outside
the temporary home and checkout. Codex runs in `workspace-write` mode.
Go tests cover conflicting saves, switching checkouts, reuse across CLI
formats, cleanup, disabled caching and read-only destinations.

On Linux, `TestPluginInstall` starts each agent without the build directory
on its `PATH`. A local substitute for `curl` supplies the archive and
checksums. Set `CRUMB_TEST_RELEASE` to an absolute release directory with
`SHA256SUMS` to exercise the packaged commands. Otherwise the test uses
GNU tar to package the local build. The ordinary Go suite also simulates
the six target platforms, checksum failures and offline restarts.

## Build a compact release

To build all the downloadable packages, see
[Test release packaging](releases.md#test-release-packaging).

```sh
go run ./tools/build -eval
bin/release/crumb-viewer -html cmd/crumb/testdata/search.crumb.diff \
  > bin/search.html
```

The build verifies the Go module cache, strips debugging information and shares
one set of compiled Tree-sitter grammars between `crumb` and `crumb-viewer`.
Omit `-eval` to build just those two commands. Use `-out DIR` to change the
release directory.

Deploy the entire directory together. Both commands resolve the grammar
directory beside the executable, including when invoked through a symlink. They
check the table count on startup and load grammars on demand. Protect the
tables like the binaries themselves. For independently movable executables, use
`go install -trimpath -ldflags="-s -w" ./cmd/crumb ./cmd/crumb-viewer`, which
embeds all grammars in each program.

In a Linux amd64 build with Go 1.27.5, the agent used 19.7 MB, the viewer 24.5
MB and the evaluator 8.7 MB. The 206 shared grammar tables added 16.3 MB,
bringing the binaries and tables to 69.2 MB. The
[local evaluation cache](evaluation.md#local-embeddings-and-negation) is
separate. Use `go version -m bin/release/crumb-viewer` to see which modules a
particular executable links.

The compact build copies [CRUMB's AGPLv3 licence](../LICENSE) to `LICENSE` and
the [HTML viewer's 0BSD licence](../internal/viewer/web/LICENSE) to
`LICENSE-HTML`. It also includes `LICENSE-gotreesitter` and
`THIRD_PARTY_NOTICES-gotreesitter` from the pinned grammar module.

Both builds include [GPLv3 grammars for Caddy, disassembly and jq, and an MPL
2.0 grammar for Nim](https://github.com/odvcencio/gotreesitter/blob/v0.59.0/docs/licensing.md#copyleft-grammars-gpl-30-and-mpl-20).
The compact build moves the tables into a shared directory and still links
the Caddy, disassembly and Nim scanners into both commands. Before distributing
binaries, provide the corresponding source under the applicable licences and
include the required notices for the other dependencies.

## Replay the evaluation references

```sh
go test ./cmd/crumb -run TestReferenceFolds -v
go test ./cmd/crumb-eval
```

The first test feeds known previews through the agent and checks the resulting
folds. It also checks that unsupported Visual Basic input stays open. The
evaluator test builds the real generator and runs a model and effort matrix
with local judge replies and synthetic cached vectors.

To exercise the
[native INT8 graph](evaluation.md#local-embeddings-and-negation), token IDs,
truncation and sensitivity to negation, use a cgo-enabled Go toolchain with a C
compiler. The first run downloads the verified runtime and model. This check
needs no judge or API key.

```sh
CRUMB_TEST_ONNX=1 go test -count=1 ./cmd/crumb-eval -run TestLangCache -v
```

For blind runs against a provider, see [Evaluating the agent](evaluation.md).

### Benchmark embedding comparisons

Compare the scalar and SIMD builds on the same machine. These benchmarks use
synthetic vectors and a temporary cache. They exclude model
inference and judge calls.

```sh
go test ./cmd/crumb-eval -run '^$' \
  -bench 'Benchmark(Cosine|PreparedSimilarity)$' -benchmem -count=5
GOEXPERIMENT=simd go test ./cmd/crumb-eval -run '^$' \
  -bench 'Benchmark(Cosine|PreparedSimilarity)$' -benchmem -count=5
```

The second build uses NEON on arm64 and checks for AVX2 at runtime on amd64.
Run `GOEXPERIMENT=simd go test ./cmd/crumb-eval -run TestCosine` to compare the
results with scalar arithmetic.

To check the arm64 instructions from another architecture, cross-compile the
tests and run them with QEMU user-mode emulation. Use
native hardware for timings.

```sh
mkdir -p bin
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOEXPERIMENT=simd \
  go test -c -o bin/eval-arm64.test ./cmd/crumb-eval
go tool objdump -s '/crumb-eval\.cosineProducts$' bin/eval-arm64.test
qemu-aarch64 bin/eval-arm64.test -test.run '^TestCosine' -test.v
```

## Go linting

Install the
[golangci-lint v2.16.0 binary](https://github.com/golangci/golangci-lint/releases/tag/v2.16.0)
on your `PATH`. Run `golangci-lint run ./...` once after a batch of edits.
It caches results and runs vet, Staticcheck's `SA` checks, error handling,
unused code and other checks together. [The configuration](../.golangci.yml)
skips formatting and style rules and limits gosec to high-confidence,
high-severity findings.

CRUMB uses `cyclop` to enforce a maximum McCabe cyclomatic complexity of 10 per
Go function, including tests. When a function crosses the limit, separate the
decisions it makes into named operations. For background, see NASA’s
[Cyclomatic Complexity and Basis Path Testing Study](https://ntrs.nasa.gov/api/citations/20205011566/downloads/20205011566.pdf).

To check for known vulnerabilities, run
`go install golang.org/x/vuln/cmd/govulncheck@v1.11.0` once and put the Go
binary directory on your `PATH`. Run `govulncheck ./...` separately because it
queries the online Go vulnerability database.

## Check the example manually

```sh
go run ./cmd/crumb-viewer cmd/crumb/testdata/search.crumb.diff
```

Press `]` and Enter. The deferred search term should expand while the memoized
filter stays folded. Press `e` to see both originals under one hunk header.
Press `c`, then `n`, to see the condensed documentation.

Press `?` to check the shortcuts, then Esc to return. Type `/deferred.trim()`
and press Enter. The first fold should open with the match highlighted. Press
Esc to clear the search and `q` to quit.

To check the [browser viewer](viewers.md#browser-and-ci), try both the
standalone and served versions of the example. Click **Collapse files**, search
for `deferred.trim()` and verify that only `Search.tsx` opens. Search for
`project` and use Enter and Shift-Enter to move across files. On a large patch,
compare `document.querySelectorAll(".diff .line").length` in the browser
console before and after jumping to the last match. It should reflect the
nearby rows, even when all folds are expanded.

## Replay public pull requests

These optional tests use exact patches and hand-written model replies, not a
live provider. The fixtures exercise Go locking changes, Python header
handling, and JavaScript dependency checks. Each replay requires a valid
preview, byte-for-byte patch recovery, and an expandable HTML section.

```sh
mkdir -p bin/pr-fixtures
base=https://patch-diff.githubusercontent.com/raw
curl -fLsS "$base/golang/go/pull/83918.diff" -o bin/pr-fixtures/83918.diff
curl -fLsS "$base/psf/requests/pull/7015.diff" -o bin/pr-fixtures/7015.diff
curl -fLsS "$base/prettier/prettier/pull/17161.diff" \
  -o bin/pr-fixtures/17161.diff
CRUMB_PR_FIXTURES="$PWD/bin/pr-fixtures" \
  go test ./cmd/crumb -run TestPublicPullRequests -v
```

Digests are pinned in `cmd/crumb/public_pr_test.go`. If a download changes,
inspect the new patch and the expected folds before
updating the fixture digest.
