# CRUMB - Code Review Using Model Briefs

<p align="center">
  <img src="docs/crumb.svg" width="208" alt="CRUMB">
</p>

**CRUMB** is an open source AI code review tool for large Git diffs and
pull requests. A **model brief** is a short preview that a language model
writes to summarise a block of changes. For example, CRUMB can fold a loop
into a single descriptive function call. Expand the brief in your terminal
or browser to see the exact lines added and removed.

## Install CRUMB

Download a [release](https://github.com/dense-analysis/crumb/releases/latest)
for Linux, macOS or Windows. The [installation guide](docs/releases.md)
covers Debian and RPM packages, portable archives and checksums.

To build from source with Go 1.27.5 or later, run this from the CRUMB
checkout. Make sure Go's binary directory is on your `PATH`.

```sh
go install ./cmd/crumb ./cmd/crumb-viewer
```

## Use CRUMB in your coding agent

CRUMB uses your agent's model and usage allowance. No CRUMB API key or Go
installation is needed. On first startup the plugin
[downloads its matching release](docs/plugins.md#automatic-installation)
for Linux, macOS or Windows on AMD64 or ARM64. Install Git first.

### Claude Code

```sh
claude plugin marketplace add dense-analysis/crumb
claude plugin install crumb@dense-analysis
```

### Codex

```sh
codex plugin marketplace add dense-analysis/crumb
codex plugin add crumb@dense-analysis
```

### OpenCode 2

```sh
opencode plugin add 'github:dense-analysis/crumb#main::path:plugins/opencode'
```

### Try it

Restart your agent in a Git repository. Run `/crumb-review staged` in
Claude Code or OpenCode, or `$crumb:crumb-review staged` in Codex.
Repeat to update the cached review. Codex gives you a clickable link
locally and an HTML file in Docker Sandboxes. In other agents, add
`--web` for a [browser link](docs/plugins.md#view-a-review).

In the Codex desktop app, use **Ask for changes** to [highlight lines in
the diff][annotate] and request an edit or ask a question in context.

[annotate]: docs/plugins.md#annotate-a-diff-in-codex

## Choose a model

For standalone generation, switch to the Git repository you want to review.
For OpenAI, replace `your-model-id` with a model you have access to and save
your API key in the OS keyring.

```sh
export CRUMB_MODEL=your-model-id
crumb credentials set
```

CRUMB also reads `CRUMB_API_KEY` from the environment or a local
[`.env` file](docs/models.md#local-env-file). Prefer the OS keyring for API
keys. It keeps them out of plaintext files and ties each key to its API
endpoint.

For a local LLM or another OpenAI-compatible provider, see
[model setup](docs/models.md#choose-a-provider).

## Review staged changes

To review AI-generated code before you commit, stage the changes you want to
inspect. Run `crumb` to generate a CRUMB diff, then open it in the terminal
with `crumb-viewer`.

```sh
crumb -staged -o review.crumb.diff
crumb-viewer review.crumb.diff
```

Press `]` to jump to the next preview, **Enter** to expand or collapse it,
`/` to search the full diff and `q` to quit.

After staging more edits, rerun `crumb -staged` to
[reuse unchanged folds](docs/generating-reviews.md#update-a-review).

## Review a pull request locally

Check out the branch for a GitHub pull request or GitLab merge request.
If it targets `main`, use `main...HEAD` to review changes since the two
branches diverged. Open the URL printed by `crumb-viewer` in your browser.

```sh
crumb -o pr.crumb.diff main...HEAD
crumb-viewer -web pr.crumb.diff
```

Repeat the same comparison to reuse previews from the
[review cache](docs/generating-reviews.md#manage-cached-reviews).
This works with stdout, `-o` and the coding agent plugins. Use
`-no-cache` to skip the cache for one review.

## Share a review

Anyone with `crumb-viewer` can open a `.crumb.diff` file offline without an
API key. For someone without CRUMB, export a standalone HTML page.

```sh
crumb-viewer -html review.crumb.diff > review.html
```

**Both files contain the full diff**, including everything that's folded.

## CRUMB diff format

A `.crumb.diff` file is a
[unified diff](https://www.gnu.org/software/diffutils/manual/html_node/Detailed-Unified.html).
[`# CRUMB 1` annotations](docs/artifact-format.md) at the end of hunk headers
tell the viewer which lines to fold and what to show in their place.
Ordinary patch tools can apply the diff directly.

## Learn more

- [Use the Git diff viewer in the terminal or browser](docs/viewers.md)
- [See what CRUMB folds and what it leaves open](docs/folding.md)
- [Configure models and credentials](docs/models.md)
- [Review a Git branch or patch file](docs/generating-reviews.md#choose-the-input)
- [Automate Git diff summaries in CI](docs/generating-reviews.md#publish-from-ci)
- [Compare models and track review quality](docs/evaluation.md)
- [Run the tests](docs/testing.md)
- [Build a compact release](docs/testing.md#build-a-compact-release)
