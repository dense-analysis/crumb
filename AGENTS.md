# CRUMB AGENTS.md

## Acting as an Agent

* If the user sends multiple messages in a conversation for different tasks,
  fork off subagents to deal with the different tasks.

## Coding Standards

* Keep Markdown documentation lines less than 80 characters.
* Run `golangci-lint run ./...` once per batch of Go changes, in the same shell
  call as the tests.
* Keep McCabe cyclomatic complexity at 10 or below for every Go function,
  including tests.
* Before adding or updating any dependency, check [OSV.dev](https://osv.dev/)
  for vulnerabilities and malicious package reports affecting the exact package
  and proposed version. Do not use compromised versions.
* structs and fields should have brief documentation for them written in
  comments inline.
* Write single sentence comments on function at least describing what they are
  doing, but be descriptive of what the side effects and output will be moreso
  than implementation details that will change over time. Don't keep constantly
  updating comments for no reason.
* You absolutely cannot implement any part of CRUMB's agent, evals, viewer,
  or CI checks in Python or JavaScript. Write everything in Go.
* Use strong types for code, and avoid just having strings and byte arrays
  being passed around all over the place.

## Laws of CRUMB design

* Preserve the source indentation of code previews wherever safe. Match
  the original tabs and spaces and keep relative indentation on nested
  lines. Never shift whitespace inside multiline literals.
* Keep each language's [syntax rules](docs/viewers.md#working-on-syntax-rules)
  in its own `.go` file under `internal/viewer/syntax/`.
* Never fold
  [agent instructions or prompts](docs/folding.md#prompts-stay-open).
  Keep CRUMB's own prompts in `prompts.go` so their changes get reviewed
  in full.

## Local secrets

* Never read, print, source, edit, or request a user's `.env` file, directly or
  through another command. Use `.env.example` for reference and synthetic data
  in isolated temporary directories for tests. Always use `SecretString` in
  code for sensitive data such as an API key, so it doesn't get logged by
  accident.

## Feature documentation

* Keep Markdown documentation for each feature in `./docs/`.
    * You may link to some documentation in `README.md`.
    * @docs/artifact-format.md describes the CRUMB artifact format, and we
      should almost never change this document.
    * @docs/testing.md describes tools you may use for testing changes.
* When adding, changing, or removing a feature, update its documentation in the
  same change. Describe current behavior, examples, and limitations.
* Edit existing pages in place and keep unrelated text unchanged so Git diffs
  show what changed.
* Avoid pointlessly updating `README.md` or documentation in random files
  constantly where you don't need to.
