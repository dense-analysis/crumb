# Models and credentials

`crumb` contacts the generator model and `crumb-eval` contacts the judge.
Neither `crumb-viewer` nor a published HTML review needs an API key.

For [coding agent plugins](plugins.md), skip this setup. The host model
writes previews in the current conversation. `crumb -mcp` never loads
standalone provider settings or looks up a key.

## Local `.env` file

`crumb` automatically reads `.env` in the directory you run it from, not the
executable's directory or a parent directory. No `source` command is needed.
Start with [`.env.example`](../.env.example) and adjust the model ID and
endpoint for your provider:

```dotenv
CRUMB_MODEL=gpt-6.2-sol
CRUMB_REASONING_EFFORT=low
CRUMB_BASE_URL=https://api.openai.com/v1
```

Use one `KEY=value` per line. Values can be unquoted or enclosed in matching
single or double quotes. An optional `export` prefix and whitespace-separated
`#` comments are supported. The generator treats values literally, without
running shell commands, expanding variables or exporting local settings to
child processes. The [evaluator](evaluation.md#grade-against-human-references)
reads the same file and passes the generator endpoint and any configured
`CRUMB_API_KEY` to its isolated generator process.

Generator precedence is **explicit flags → process environment → `.env` →
OS keyring for credentials → defaults**. For the model and base URL, nonempty
`CRUMB_*` values take priority over their `OPENAI_*` counterparts within each
source. An exported `OPENAI_MODEL` therefore overrides `CRUMB_MODEL` in the
file. The generator's only API key variable is `CRUMB_API_KEY`.

Use a private, untracked regular file. CRUMB rejects symlinks and Git-tracked
`.env` files. This checkout ignores `.env`; add the same rule in other
repositories where you use it. The credential commands use the same base URL
resolution. `crumb-viewer` and reviews with no pending model work skip `.env`
configuration.

## Choose a provider

Set the model ID and, for a custom provider, the API base.
These are example values:

```sh
export CRUMB_MODEL='your-model-id'
export CRUMB_BASE_URL='https://models.example.com/v1'
export CRUMB_REASONING_EFFORT='low'
```

| Flag | Environment, in precedence order | Default |
| --- | --- | --- |
| `-model` | `CRUMB_MODEL`, `OPENAI_MODEL` | No model; show original rows |
| `-base-url` | `CRUMB_BASE_URL`, `OPENAI_BASE_URL` | OpenAI |
| `-reasoning-effort` | `CRUMB_REASONING_EFFORT` | Omit the effort field |
| `-responses-transport` | — | `auto` |
| `-key-source` | — | `auto` |

Flags override environment values. Use an effort accepted by your model or
`-reasoning-effort ''` to use the provider default. This example uses the
default base URL, `https://api.openai.com/v1`, with credentials configured.

```sh
mkdir -p bin
go run ./cmd/crumb -model gpt-6.2-sol -reasoning-effort low -staged \
  > bin/review.crumb.diff
```

### Chat Completions or Responses

For an OpenAI-compatible server, a custom base URL selects Chat Completions. A
full URL ending in `/chat/completions` or `/responses` selects that API
explicitly. On `api.openai.com`, CRUMB selects Responses for model IDs starting
with `gpt-4.1`, `gpt-5`, or `gpt-6`, except IDs containing `-chat`.

Responses requests set `store: false`. On the official HTTPS endpoint, `auto`
tries one persistent WebSocket. Concurrent workers use
[named streams](https://developers.openai.com/api/docs/guides/websocket-mode)
on that connection. Each batch starts a fresh conversation. Follow-up turns
send only new inputs with the previous response ID. The worker retains
reasoning items, calls and tool results in their original order. If OpenAI
loses a previous response ID, CRUMB first retries the complete history on the
same socket. In `auto` mode the affected worker can replay that history over
HTTP after a transport failure. Authentication failures and rate limits stop
the attempt. See [HTTP 401](#resolve-an-http-401).

Use `-responses-transport websocket` to require WebSockets. A rejected upgrade
or broken connection stops the command with a nonzero exit status and no HTTP
POST. Use a full URL ending in `/responses` for a custom gateway. The `http`
setting skips the upgrade.

To require WebSockets and use the configured CRUMB credential, run

```sh
go run ./cmd/crumb -staged -model gpt-6.2-sol \
  -responses-transport websocket > review.crumb.diff
```

In a [call log](generating-reviews.md#log-model-calls), look for
`responses_websocket` with status `ok`. HTTP 101 on the initial upgrade means
the connection opened. Later turns on the same socket need no new upgrade.

### Prompt caching

For OpenAI Responses with GPT-5.6 and GPT-6 model IDs, CRUMB places reusable
guidance before the patch in an initial developer message. Its
[prompt cache policy](https://developers.openai.com/api/docs/guides/prompt-caching)
depends on the request.

- [Planned steps](folding.md#planning-steps) use one turn in explicit mode
  without a cache breakpoint. Each request includes only the short instructions
  for naming helpers, writing call sites or condensing
  prose, regardless of review size.
- Numbered diffs place a breakpoint after the instructions. A worker starts
  with implicit caching enabled. After a single-turn batch, its next request
  uses explicit caching so a one-off patch can avoid a cache write. Repairs
  re-enable implicit caching for the growing conversation.

The per-call log shows the selected `cache_mode`. Older OpenAI Responses models
get a stable routing key. Custom providers receive the compatibility request
without OpenAI-specific cache options.

Cache writes can cost more than ordinary inputs. Short prompts, changes to
earlier messages and provider routing can limit reuse. Check
[call logs and usage](generating-reviews.md#log-model-calls) for
read and write counts.

For planned blocks on custom Chat Completions endpoints without an explicit
reasoning effort, CRUMB sets `max_tokens` to 128 plus 32 per name, 64 per
paragraph or 96 per code replacement, capped at 1,536. This limits repeated
output on small models. A provider can still truncate a reply, and a custom
endpoint must accept this field. The cap does not apply to Responses, official
OpenAI requests, numbered diffs or calls with a selected reasoning effort.

## Store a local key

```sh
go run ./cmd/crumb credentials set
go run ./cmd/crumb credentials delete
go run ./cmd/crumb credentials set -base-url https://models.example.com/v1
```

`set` prompts without echo in an interactive terminal. Run it again to replace
the key. `delete` removes the saved key for that endpoint only. Use the same
base URL for setup and generation. Chat Completions and Responses share a key
for the same base; query parameters aren't part of the keyring account.

The evaluator can reuse this key at the same endpoint. Use
`crumb-eval credentials set` to store a
[separate judge key](evaluation.md#judge-api-keys), even when
both models share an endpoint.

The native backend is macOS Keychain, Windows Credential Manager, or a running
Secret Service session on Linux. If a required key is unavailable, unlock the
keyring or supply an environment variable. A custom endpoint may accept
unauthenticated requests.

## Environment keys and CI

With `-key-source auto`, CRUMB checks `CRUMB_API_KEY` in the process
environment, then `CRUMB_API_KEY` in `.env`, then the OS keyring. The first
nonblank value wins. CRUMB ignores `OPENAI_API_KEY` in both locations. Use
`-key-source env`, `-key-source file` or `-key-source keyring` to select just
one source. An empty selection fails before sending any patch. The model and
endpoint still follow their usual precedence. Supply the bare API key. CRUMB
trims surrounding whitespace and accepts a pasted `Bearer ` prefix on both HTTP
and WebSocket requests. The generator and evaluator load only the settings each
command supports. Model IDs, base URLs and reasoning efforts are ordinary
strings. Both `CRUMB_API_KEY` and `CRUMB_JUDGE_API_KEY` use `SecretString`.
Formatting, JSON, text marshaling and Go's structured logger receive
`[REDACTED]` for these keys. Code must explicitly call `Reveal()` to use the
value, for example when setting an authorization header. The key is still
present in process memory, and a revealed string or request header needs the
same care as the key itself. Map a CI secret to `CRUMB_API_KEY` for the
generation step. Never put keys in tracked files, command arguments, or URLs.
Use HTTPS for remote providers. Environment and `.env` keys override the
keyring **even when you change providers**. Check the destination before
running CRUMB and prefer the endpoint-specific keyring for local secrets.

## Resolve an HTTP 401

CRUMB reports the source of the rejected credential on stderr and exits with an
error. It keeps the key, provider message and endpoint URL out of the
diagnostic. It never retries a 401 with another key or transport. A 401 during
the WebSocket handshake occurs before the model receives a prompt. Several
workers can log the same rejected upgrade.

If an exported `CRUMB_API_KEY` overrides the one you intended to use for
OpenAI, select the local file and pin the endpoint for this run.

```sh
go run ./cmd/crumb -staged -key-source file \
  -base-url https://api.openai.com/v1 > review.crumb.diff
```

If the selected key still fails, check its provider, project access and
validity. See
[OpenAI's authentication errors](https://developers.openai.com/api/docs/guides/error-codes#401---invalid-authentication).
To replace a keyring credential, run `go run ./cmd/crumb credentials set` for
the same endpoint and select `-key-source keyring` when generating the review.
