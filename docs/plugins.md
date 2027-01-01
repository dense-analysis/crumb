# CRUMB in coding agents

[Install the plugin](../README.md#use-crumb-in-your-coding-agent).

## Automatic installation

Restart the agent after installing the plugin. The first time the agent
starts CRUMB's MCP server, the plugin checks its private cache. It can
also use `crumb` and `crumb-viewer` on the agent's `PATH` if both report
the plugin's exact release with `-version`.

Otherwise it downloads the [portable archive](releases.md) and
`SHA256SUMS` for that version from GitHub Releases. It verifies the
archive before extracting both commands and their shared grammars.
The download runs in the agent's environment, including inside a Docker
Sandbox. Allow HTTPS access to GitHub and its release asset hosts there.
The plugin never requests `latest`. A version without published assets
needs matching local commands.

The launcher uses Git's shell, `curl`, `awk` and `sha256sum` or `shasum`.
Linux and macOS use `tar`. On Windows use Git for Windows with `unzip` or
the system `tar.exe`. Both AMD64 and ARM64 are supported on all three.
No Go toolchain or administrator privileges are needed.

Each bundle lives in `~/.cache/crumb/bin/crumb_VERSION_OS_ARCH`. The
agents can share it, including offline. The plugin leaves your shell's
`PATH` unchanged. For standalone commands such as `crumb cache`, add the
bundle directory to your `PATH` or [install the CLI](releases.md).
After closing the agents, you can remove a damaged or unused version
directory. The next start downloads it again if needed. This is separate
from the [review cache](#manage-cached-reviews).

If the first connection times out, wait for the download to finish and
restart the agent. For an offline install, extract the matching portable
archive and put its directory on the agent's `PATH` before starting it.

## Review changes

Use one command to generate, update and view a review. With no arguments,
the default is tracked changes since HEAD. A project can tell its agent to
use a different default. For example, this checkout asks Codex to review
staged changes. Run the command again after more edits to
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

The plugin, skill and MCP server provide CRUMB artwork for graphical
clients. The tools also supply titles such as **Validate CRUMB previews**.
Codex decides which icons and titles appear in the activity row and how
it displays Thinking summaries. For longer reviews the skill asks the
agent to post short progress updates in chat.

#### Annotate a diff in Codex

In the Codex desktop app, run `$crumb:crumb-review` without `--web`.
When the built-in browser is available, Codex opens CRUMB's interactive
HTML diff in the sidebar beside your chat.

1. Select a file and click a folded preview to reveal the changed lines.
2. Choose **Ask for changes** in the browser toolbar and highlight the
   lines you want to discuss.
3. Type a question or edit request and send the annotation to Codex.

The annotation gives Codex the selected lines in context. For example,
highlight a call to `write(temp)` and ask “What did this callback replace?
Explain without editing.” To request a change, try “Add a test that checks
the original file survives if this write fails.”

After Codex edits the code, run `$crumb:crumb-review working` to review
the result, including unstaged changes.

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

To review a pull request without switching branches, ask for a range
such as `origin/main...origin/feature`. Both refs must be available
locally. A single ref compares that ref to the working tree and can
include local edits.

### Ask in your own words

CRUMB can match a short request to a Git selection locally. In Codex,
type one of these requests after `$crumb:crumb-review`.

| Request | What CRUMB reviews |
| --- | --- |
| `review my staged changes` | The index against HEAD |
| `show me what's unstaged` | Tracked edits since staging |
| `my uncommitted changes` | Staged and unstaged changes |
| `feature/Search` | Working tree compared with the branch tip |
| `a1b2c3d` | Working tree compared with that commit |
| `review commit a1b2c3d` | Only that commit, against its first parent |
| `the last commit` | `HEAD^..HEAD` |
| `from v1.0 to v1.1` | `v1.0..v1.1` |
| `origin/main to now` or `origin/main to HEAD` | `origin/main..HEAD` |
| `review this branch against main` | `main...HEAD` |

You can omit `from` in `from A to B` and use `up to`, `through` or `until`
in place of `to`. For example, `origin/main up to the current commit`
ends at `HEAD`, excluding staged and unstaged edits. At the end of a
spoken range, `now` means `HEAD`. To name a branch called `now`, use a
literal range such as `origin/main..now` or put the name in backticks.

Literal ranges keep their two or three dots. CRUMB preserves case and
checks that each ref resolves unambiguously to a commit in the selected
checkout. For `review branch feature/Search`, it also checks for a local
or remote-tracking branch with that name. Use `commit` before a full or
abbreviated ID to exclude later edits. That form needs the commit's first
parent locally.

The entire selection must match. If you ask for `staged except tests`,
name an unknown ref or include extra instructions, CRUMB gives the whole
request back to the agent to interpret. Any pending review stays open.

For another checkout, name its directory in your request. For example,
“Review unstaged changes in /work/api with CRUMB.” The agent passes
`repository` to `generate` and `view`. Without it, Git runs in the MCP
server's launch directory. Changing directories in a separate shell
doesn't move the server. Reviews include the whole worktree even when
Git's `diff.relative` setting is enabled.

### Update a review

Repeat the same request to update the saved patch, even in a new session.
Each worktree and branch gets separate files for `working`, `staged`,
`unstaged` and each exact revision or range. A detached HEAD uses its
commit ID. Moving a checkout or renaming a branch starts a new cache.
On the first update, CRUMB can reuse matching previews from an older
single-hash cache file in the same directory.

For example, `main...HEAD` reuses previews as you add commits.
Switching to `staged` or `main..HEAD` leaves that review intact. As with
[the CLI](generating-reviews.md#update-a-review), only changes that
need new previews go to the model. An empty diff clears that selection.

The agent reports the saved path. If two sessions update the same file,
the first successful save wins. Repeat the interrupted request to use
the latest changes. CRUMB rebuilds corrupt cached reviews automatically.

To keep a copy outside the cache, ask “Review main...HEAD with CRUMB
and save it as pr.crumb.diff.” Requesting the same filename updates
that file in the selected directory, even if you change selections.
The plugin checks an existing export is a patch before replacing it.
Only the cache supplies previews. Keep exports out of the index.

### Manage cached reviews

All three agents and the CLI use the same
[review cache](generating-reviews.md#manage-cached-reviews) when they
share a home and checkout. Run `crumb cache` in the agent's environment
to see the active directory and limits. Use `crumb cache disable` to
stop reuse and storage across sessions. For one fresh review ask for
`--no-cache`. The agent passes `no_cache: true` to `generate`.

Keep the cache in a private directory that the local MCP server can
read and write. For example, run `crumb cache dir /mnt/private` to use
`/mnt/private/crumb/reviews` on a persistent mount. Run the command
in each separate home. Matching paths alone do not guarantee a hit
across machines or containers. CRUMB also checks filesystem identity.

The MCP server opens cached patches directly for `view`. This avoids
depending on a shell's access to external files. [Codex][codex-files]
protects `.git` in its workspace sandbox. [Claude Code][claude-files]
runs local MCP servers outside its Bash sandbox. [OpenCode][oc-files]
has separate permissions for external directories and MCP actions.
If a terminal viewer cannot read the file, request `--web`.

[codex-files]: https://developers.openai.com/codex/agent-approvals-security
[claude-files]: https://code.claude.com/docs/en/sandboxing
[oc-files]: https://opencode.ai/docs/permissions/

With caching disabled or unavailable, the plugin puts unnamed reviews
and their HTML pages in a private temporary directory. Open them before
disconnecting. A normal disconnect removes those files. A forced exit
can leave them behind. To keep the review, request a named export.
Both patches and HTML include the full diff.

### Model usage and privacy

CRUMB builds [dependency previews](folding.md#dependency-changes) locally.
The agent's current model supplies previews for eligible source and prose.
The session's usual usage limits, billing and data policies apply. If the
agent itself uses a metered API, the provider can charge for those turns.
Only review changes you are allowed to share with the agent and its provider.

All three integrations launch `crumb -mcp` over standard input and output.
CRUMB implements the tools and review prompt in Go using the standard
library. The server accepts newline-delimited JSON-RPC messages up to
16 MiB each and stops when the agent disconnects.

The MCP `review` prompt can give the host exact `generate` or `view`
arguments. Requesting a prompt never starts a review. Skills can call
`generate` with `source: "request"` and the user's selection verbatim
in `changes`. A matching Git selection starts the review immediately.
If CRUMB asks for interpretation, the agent can choose an explicit source
and retry without `changes`, or open an existing file with `view`.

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

Keep the review in one conversation and repeat the same selection. CRUMB
reuses saved decisions locally first. For new work it keeps the tool
definitions fixed and appends one batch at a time. Repeated batches of the
same kind skip the instructions already in context. Repairs send feedback
without replaying the source or the agent's earlier answers. The request
ID comes last so the preceding text stays identical for identical work.

Today the host can still spend tokens invoking tools, even when CRUMB
saves a review without asking for previews. The goal is for a plugin to
match the request and check the entire diff before the first model turn.
For example, if a patch only adds recognized tests, CRUMB could
[fold the test functions](folding.md#local-folds), save the patch and
open the review without spending any model tokens. An uncertain selection
or a change that needs a new model preview would still go to the agent.

The host controls prompt caching. Keeping the same model and conversation
lets it reuse the unchanged prefix. Clearing or compacting history can
interrupt reuse. Only the host's usage reports can confirm cache hits.
See the guides for [OpenAI][openai-cache], [Claude Code][claude-cache]
and [OpenCode][opencode-cache].

[openai-cache]: https://developers.openai.com/api/docs/guides/prompt-caching
[claude-cache]: https://code.claude.com/docs/en/costs#prompt-cache-statistics
[opencode-cache]: https://opencode.ai/docs/models/#prompt-caching

## View a review

Local Codex sessions show an **Open CRUMB review** link by default,
including in the CLI. Graphical Codex also opens the built-in browser
when available. Use `--web` for just the link. OpenCode hands its terminal
to `crumb-viewer`. Claude Code uses an interactive terminal when available
with `crumb-viewer` on your shell's `PATH`. Otherwise it calls `view`.

In Docker Sandboxes, CRUMB returns standalone HTML instead. The MCP
server checks for `SBX_HOST_SESSION_ID`, the `/run/sbx/skills-shared`
directory or `/run/sandboxes-dockerd.pid`. The filesystem checks work
when Codex filters environment variables. If none of these markers are
present, CRUMB defaults to a local web link. For other remote sessions
without port forwarding, ask for offline HTML.

Open the HTML path in your browser. Cached pages survive agent exit.
Refresh the tab after updating the same review. Both the HTML and the
saved patch contain the full diff.

On a shared checkout, open `.git/crumb/<id>.html` from the host. This
works in a [mounted Docker Sandbox][sbx] without forwarding ports.
Named reviews use the checkout containing the file. A cached patch can
only export there when the selected checkout matches its cache key.
Linked worktrees, read-only Git metadata, mismatched checkouts and
files outside a repository use the user cache.

If the host cannot see the file, copy it from the sandbox. For example,
run this on the host with your sandbox name and the reported path.

```sh
sbx exec my-sandbox cat /path/to/review.html > "$HOME/crumb-review.html"
```

[sbx]: https://docs.docker.com/ai/sandboxes/usage/

On the same machine, add `--web` for a clickable loopback URL. The
`view` tool serves a snapshot of a regular `.crumb.diff` file until
another web view succeeds or the MCP server stops. Only the live viewer
offers the raw diff and JSON downloads.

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

Use a fresh home with a [local build](testing.md#build-a-compact-release)
on `PATH` to test unpublished changes without reusing a downloaded bundle.

In each agent, stage a sample change, generate a review and open it. Then
open the search example without CRUMB credentials. Click the first preview
in `Search.tsx`. Check that `deferred.trim()` appears and
`useMemoizedNameFilter` stays folded. Compare **Raw diff** before and
after. [Agent integration tests](testing.md#test-the-agent-plugins) use
local replies and temporary files.

## Publish the plugins

Use the [release command](releases.md#publish-a-release) to set all three
versions. Edit `plugins/opencode/launch.sh` for launcher changes and rerun
the command to regenerate `plugins/crumb/.mcp.json`. The embedded copy
lets Codex launch the server from the reviewed checkout without assuming
a plugin installation path. Check the packages before release.

```sh
claude plugin validate --strict .claude-plugin/marketplace.json
claude plugin validate --strict --profile directory plugins/crumb
(cd plugins/opencode && npm pack --dry-run)
```

Publish the matching release before merging the version bump to `main`.
The public GitHub repository hosts the `dense-analysis`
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
