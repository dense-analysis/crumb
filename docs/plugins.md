# CRUMB in coding agents

[Install the plugin](../README.md#use-crumb-in-your-coding-agent).
The agent needs both `crumb` and `crumb-viewer` on its `PATH`.

## Review changes

Use one command to generate, update and view a review. With no arguments,
it reviews tracked changes since HEAD. Run it again after more edits to
[reuse unchanged previews](generating-reviews.md#update-a-review).

### Claude Code

```text
/crumb-review staged
/crumb-review unstaged
/crumb-review main...HEAD --web
/crumb-review review.crumb.diff
```

If another command uses the same name, use `/crumb:crumb-review`.

### Codex

Type `$` to pick the skill. Codex prefixes it with the plugin name.

```text
$crumb:crumb-review staged
$crumb:crumb-review unstaged
$crumb:crumb-review main...HEAD --web
$crumb:crumb-review review.crumb.diff
```

### OpenCode

In OpenCode 2's terminal interface, press `q` to return from the viewer.

```text
/crumb-review staged
/crumb-review unstaged
/crumb-review main...HEAD --web
/crumb-review review.crumb.diff
```

### Choose the changes

- `working` includes staged and unstaged changes to tracked files.
- `staged` compares only the index to HEAD.
- `unstaged` compares tracked files to the index, like `git diff`. It
  excludes staged changes and untracked files.
- A Git revision or range reviews that comparison. For example,
  `main...HEAD` starts at the merge base.
- A `.crumb.diff` path opens a saved review without regenerating it.

By default the agent saves `review.crumb.diff` in its working directory.
An empty diff replaces the old review with an empty file. Keep reviews
out of the index. You can also ask in plain language, for example
“Review main...HEAD with CRUMB and save it as pr.crumb.diff.”

### Model usage and privacy

The agent's current model supplies the previews. The session's usual
usage limits, billing and data policies apply. If the agent itself uses a
metered API, the provider can charge for those turns. Only review changes
you are allowed to share with the agent and its provider.

All three integrations launch `crumb -mcp` over standard input and output.
CRUMB implements the tools and review prompt in Go using the standard
library. The server accepts newline-delimited JSON-RPC messages up to
16 MiB each and stops when the agent disconnects.
The `generate` tool snapshots the selected patch and returns a batch of
source blocks or numbered rows, paths and nearby context. The agent calls
`answer` with its proposed previews. CRUMB checks them locally and returns
any repair request, the next batch or the final path. Large changes can
take several turns.
[Excluded files](generating-reviews.md#control-model-access) stay out of
model requests. The saved file contains the **entire patch**.

CRUMB uses one pending review per server. Starting a new generation or
disconnecting discards unfinished work. No separate model runs if the host
cannot finish. This mode skips CRUMB's provider settings, credentials and
keyring. To use a separately configured provider with the standalone
generator, follow [model setup](models.md) in a terminal. Never paste a key
into chat.

### Keep model usage down

Keep the review in one conversation and reuse its output filename. CRUMB
reuses saved decisions locally first. For new work it keeps the tool
definitions fixed and appends one batch at a time. Repeated batches of the
same kind skip the instructions already in context. Repairs send feedback
without replaying the source or the agent's earlier answers. The request
ID comes last so the preceding text stays identical for identical work.

The host controls prompt caching. Keeping the same model and conversation
lets it reuse the unchanged prefix. Clearing or compacting history can
interrupt reuse. Only the host's usage reports can confirm cache hits.
See the guides for [OpenAI][openai-cache], [Claude Code][claude-cache]
and [OpenCode][opencode-cache].

[openai-cache]: https://developers.openai.com/api/docs/guides/prompt-caching
[claude-cache]: https://code.claude.com/docs/en/costs#prompt-cache-statistics
[opencode-cache]: https://opencode.ai/docs/models/#prompt-caching

## View a review

OpenCode can hand its terminal to `crumb-viewer` directly. In Claude Code
and Codex, the skill uses an interactive terminal when one is available
to the reviewer. Otherwise it provides a clickable local link. You can
open that link in your agent's built-in browser if it has one.

Add `--web` to request a browser link. The `view` tool opens a snapshot
of a regular `.crumb.diff` file and returns only a loopback URL. Open it on
the same machine while the session is running. Another successful web
view or stopping the MCP server closes the previous viewer. For a remote
session, copy the file to your machine and open it locally.

Select a file in the sidebar. Click a preview to reveal the exact additions
and deletions. Press `/` to search inside folded lines. See
[browser controls](viewers.md#browser-and-ci) for more shortcuts.

The viewer works offline without a model or key. OpenCode's terminal
command opens an existing file directly. Chat and skill invocations can
use a host model turn to call the tool. To skip that turn in any agent,
run the viewer in a terminal.

```sh
crumb-viewer cmd/crumb/testdata/search.crumb.diff
```

## Remove a plugin

Run the command for your agent and restart it.

- Claude Code uses `claude plugin uninstall crumb@dense-analysis`.
- Codex uses `codex plugin remove crumb@dense-analysis`.
- OpenCode uses the same Git package reference you installed.

```sh
opencode plugin remove \
  'github:dense-analysis/crumb#main::path:plugins/opencode'
```

## Test from a checkout

In the [README commands](../README.md#use-crumb-in-your-coding-agent) for
Claude Code or Codex, replace `dense-analysis/crumb` with the checkout path.
For OpenCode, add the absolute path of `plugins/opencode` to the `plugins`
array in your OpenCode 2 configuration.

In each agent, stage a sample change, generate a review and open it. Then
open the search example without CRUMB credentials. Click the first preview
in `Search.tsx`. Check that `deferred.trim()` appears and
`useMemoizedNameFilter` stays folded. Compare **Raw diff** before and
after. [Agent integration tests](testing.md#test-the-agent-plugins) use
local replies and temporary files.

## Publish the plugins

Set the release version in both plugin manifests under `plugins/crumb`
and in `plugins/opencode/package.json`. Check the packages before release.

```sh
claude plugin validate --strict .claude-plugin/marketplace.json
claude plugin validate --strict --profile directory plugins/crumb
(cd plugins/opencode && npm pack --dry-run)
```

Merge to `main` and [publish a release](releases.md#publish-a-release)
with both binaries. The public GitHub repository hosts the `dense-analysis`
marketplace for [Claude Code][claude-market] and [Codex][codex-market].
[OpenCode 2][opencode-git] reads `plugins/opencode` directly from GitHub.
The README commands work without a public directory listing.

For wider distribution, submit `dense-analysis/crumb` with the plugin path
`plugins/crumb` in [Anthropic's portal][claude-submit]. [OpenAI][openai-submit]
requires partner approval for plugins with a local MCP server. For OpenCode,
you can also [publish the package to npm][opencode-npm].

[claude-market]: https://code.claude.com/docs/en/plugins/publish
[codex-market]: https://developers.openai.com/plugins/build/plugins
[opencode-git]: https://opencode.ai/docs/plugins/
[claude-submit]: https://claude.ai/directory/manage
[openai-submit]: https://developers.openai.com/plugins/deploy/desktop-only
[opencode-npm]: https://opencode.ai/docs/build/plugins/
