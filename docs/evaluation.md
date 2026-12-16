# Evaluating the agent

Use `crumb-eval` to grade a saved CRUMB review or compare models on the same
Git diff. A **reference** is a [CRUMB diff](artifact-format.md) with the
previews a human reviewer wants to see. The candidate and reference must expand
to exactly the same patch.

## Compare an existing review

From the project root, build the evaluator with Go and a C compiler. Replace
`your-judge-model` with a Chat Completions model that will grade the previews.
The judge can [reuse your CRUMB API key](#judge-api-keys) at the same endpoint.

**The judge receives the full patch and the summaries.** Use a trusted local
endpoint for private changes. The first run also
[downloads a local embedding model](#local-embeddings-and-negation).

```sh
mkdir -p bin
CGO_ENABLED=1 go build -o bin/crumb-eval ./cmd/crumb-eval
export CRUMB_JUDGE_MODEL=your-judge-model
bin/crumb-eval -candidate examples/a-outline.crumb.diff
```

This compares [the outline](../examples/a-outline.crumb.diff) with
[the human reference](../examples/ground-truth/b-steps.crumb.diff).
`-candidate` prints three quality measurements without generating a new review
or writing history.

By default, CRUMB uses `examples/ground-truth/*.crumb.diff`. To use your own
references, list them after the flags. Each needs at least
one preview covering changed rows.

```sh
bin/crumb-eval -candidate review.crumb.diff reference.crumb.diff
```

## Run a model comparison

For the generator, try **`gpt-6.2-sol`** or **`gpt-6.3-astra`** at low effort.
Sol finished the Go and Markdown example faster. Astra scored higher across 20
language examples. Those scores measured text overlap and fold boundaries, so
compare both on your own patches with the same judge before choosing.

```sh
go build -o bin/crumb ./cmd/crumb
bin/crumb-eval -models gpt-6.2-sol,gpt-6.3-astra -efforts low -rounds 3
```

This runs six reviews per distinct patch. For each run, CRUMB strips the
reference previews and gives the generator the original patch in an empty
working directory. The evaluator passes `-no-cache` to `crumb` so each model,
effort and round gets fresh previews without reading or updating the review
cache. Within a trial, references for the same patch share a generation and
receive separate scores. To try a different language, append a
[sample reference](../examples/languages/) such as
`examples/languages/rust.crumb.diff`.

Rebuild `bin/crumb` after changing the generator, or use `-crumb` to select a
trusted executable that supports `-no-cache`. Add `-llm-log` for a
[private call log](generating-reviews.md#log-model-calls) per generation. Use
`-request-timeout 5m` for a slow generator.

## Grade against human references

Choose a judge that can follow code changes and return structured JSON. Budget
for one judge call per preview for precision and one more for recall, repeated
for each reference.

Flags override exported variables, which override a private
[`.env` file](models.md#local-env-file) in the working directory.

| Flag | Settings in priority order |
| --- | --- |
| `-judge` | `CRUMB_JUDGE_MODEL` |
| `-judge-url` | `CRUMB_JUDGE_BASE_URL`, `CRUMB_BASE_URL`, `OPENAI_BASE_URL` |
| `-efforts` | `CRUMB_EVAL_EFFORTS`, `CRUMB_REASONING_EFFORT` |
| `-rounds` | `CRUMB_EVAL_ROUNDS` |

Grading requires a judge model. The default API URL is
`https://api.openai.com/v1`. Live runs use one round by default.
`-models` and `-efforts` accept comma-separated lists. Each round runs every
combination. Use `-efforts default` to omit the effort field.

### Judge API keys

At the same endpoint, the judge can reuse the
[generator key](models.md#store-a-local-key) saved with
`crumb credentials set`. To save a separate judge key in the OS keyring, run
the following command and enter the key at the hidden prompt.

```sh
bin/crumb-eval credentials set
```

Use `bin/crumb-eval credentials delete` to remove only the saved judge key.
Both commands use the grading URL settings. If you pass `-judge-url` when
grading, use it for setup and deletion too.

The evaluator uses the first nonblank key in this order.

1. `CRUMB_JUDGE_API_KEY` from the environment, then `.env`.
2. The judge key saved for that endpoint in the OS keyring.
3. **Only at the generator's endpoint**, `CRUMB_API_KEY` from the environment,
   then `.env`, then the generator's saved key. If no key is available, the
   evaluator tries that endpoint without authentication.

**A different endpoint requires a dedicated judge key.** Changing the scheme,
host, port or deployment path disables generator key reuse. A base URL and its
`/responses` and `/chat/completions` forms share one endpoint. Check the
destination before setting `CRUMB_JUDGE_API_KEY`, which applies to any judge
URL. The evaluator keeps the dedicated judge key out
of the generator's environment.

### Calibrate the judge

Check that the judge recognises equivalent code and catches reversed
conditions. For an integer retry count, `attempts <= 2` means the same thing as
`attempts < 3`. The second candidate changes the condition to `attempts > 3`.

```sh
fixtures=cmd/crumb-eval/testdata
for candidate in equivalent reversed; do
  bin/crumb-eval -candidate "$fixtures/$candidate.crumb.diff" \
    "$fixtures/reference.crumb.diff"
done
```

Expect precision and recall near 1 for the equivalent condition and 0 for the
reversed one. If the judge misses either case, try another model. Repeat the
check with examples your reviewers have labelled.

## Read the measurements

Only previews covering changed rows contribute to the summaries. Inspect the
original diff to check fold boundaries and changes left open.

| Component | Default weight | What it measures |
| --- | ---: | --- |
| Answer similarity | 40% | Cosine similarity of both complete summaries. |
| Context precision | 20% | How early useful previews appear in patch order. |
| Context recall | 20% | Share of reference claims the previews support. |
| Speed | 10% | Generator time, with half credit at 10 seconds. |
| Cost | 10% | Generator input and output tokens. Half credit at 10,000. |

Live runs combine these measurements into one score. Use
`-weights 40,20,20,0,0` for quality alone or `-weights 40,20,20,10,0` if the
provider omits token counts. CRUMB normalises weights in table order and always
measures all three quality metrics.

Adjust the targets with `-time-target` and `-token-target`. To score estimated
USD instead of tokens, provide `-usd-target` and one `-price` per model. For
example, `-price demo=2,0.5,8` sets illustrative rates per million uncached
input, cached input and output tokens. An optional fourth rate covers cache
writes. Targets affect scoring and do not cap spending.

### Local embeddings and negation

Similarity alone can miss a reversed comparison or a missing “not”. The local
[embedding model](https://huggingface.co/redis/langcache-embed-v2/tree/c6c325ba8ccb6044172c97d4ba33e7e96c33f8e5)
truncates summaries at 8,192 tokens. The judge sees all previews.

The first download includes about 600 MB for the model and tokenizer plus
11–98 MB for ONNX Runtime. CRUMB verifies the downloads and caches the model
and vectors privately under the OS user cache. New embeddings require cgo on
Linux or Windows (amd64 or arm64) or macOS (arm64).

## Track builds over time

Live runs save reviews and append results to `bin/evals/history.jsonl`. Use
`-out DIR` to change the directory. Protect the saved reviews like source code.
Each row identifies the generator build, reference, settings and result. Judge
usage is recorded separately in `judge_usage`.

If grading fails, find the saved review in the row's `artifact` field and retry
with `-candidate` and the same references. A live run also fails if a code
preview misses the
[25% savings requirement](folding.md#when-a-preview-is-worth-folding). A saved
comparison warns and continues.

Render history as [Mermaid charts](https://mermaid.js.org/syntax/xyChart.html)
without a model or API key.

```sh
bin/crumb-eval -mermaid score > bin/scores.md
bin/crumb-eval -mermaid seconds > bin/timing.md
```

Other metrics include `similarity`, `distance`, `precision`, `recall`, `turns`,
`tokens`, `cached`, `writes` and `usd`. Charts group comparable runs by model,
effort, reference and scoring settings.
