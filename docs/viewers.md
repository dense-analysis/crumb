# Viewing reviews

`crumb-viewer` accepts an [annotated patch](artifact-format.md) or an ordinary
two-way unified diff. Use `-` for stdin. The viewer does not call a model. An
unannotated patch has no generated folds. To try the controls, use the
checked-in example:

```sh
go run ./cmd/crumb-viewer cmd/crumb/testdata/search.crumb.diff
```

Previews appear in the code column, separated by blank space. Code keeps
its [source indentation](folding.md#indentation) when the viewer breaks
long previews across lines. Each preview opens onto the original diff rows.

Both viewers mark a preview with `-` on a reddish background when the fold
contains deletions and no additions. A fold with any additions gets `~` on
purple, even if it also removes lines. For example, deleting a function
shows `-`, while replacing it shows `~`. Unchanged context inside a fold
doesn't count. For grouped hunks the sign covers the whole group.

## Syntax and preview layout

The terminal and browser share the same filename rules. They recognize
extensions, compound suffixes such as `.fs.glsl`, and names such as
`Dockerfile.dev`, `CMakeLists.txt` and `Gemfile`. For ambiguous extensions, the
snippet can help select the language. For example, `plot(x, y)` in a `.m` file
uses MATLAB and `[controller openDocument:file];` uses Objective-C.

Both viewers use the bundled Tree-sitter highlight queries. A snippet can
have colours even when it cannot be reformatted. Files without a matching
grammar or highlight query appear as plain text.

Visual Basic (`.vb`, `.vbnet`), Coq (`.coq`) and fixed-form Fortran (`.f`,
`.for`, `.ftn`, `.f77`) keep their original layout and appear as plain text.
The viewers treat `.v` files as V or Verilog. Free-form Fortran files such as
`.f90` support highlighting and preview formatting.

Single-line code previews wider than 76 columns can break across lines. The
viewer uses the language's parser to find lists and check the result.
Individual languages also have rules for constructs such as SQL columns, HTML
and JSX attributes, CSS declarations, Lisp forms, JSON objects and shell
commands. Go calls get the trailing comma required by a multiline call. Simple
shell commands get continuation backslashes.

Already multiline previews, prose, unknown formats and snippets that fail
validation keep their layout and wrap visually. Lines longer than 8 KiB skip
highlighting and reformatting. Only the displayed preview changes. The original
diff rows and the saved review keep their exact text.

### Working on syntax rules

Keep each language's rules in its own `.go` file under
[`internal/viewer/syntax`](../internal/viewer/syntax/). For example,
[`typescript.go`](../internal/viewer/syntax/typescript.go) defines TypeScript's
filename aliases and a wrapper for parsing fragments. Put any
language-specific formatting helpers in the same file, as
[`go.go`](../internal/viewer/syntax/go.go) does for trailing commas.

Register the rules by grammar name in
[`registry.go`](../internal/viewer/syntax/registry.go). Keep shared detection,
highlighting and layout code in the common files. Add a test for the affected
filename or code fragment so the terminal and browser stay in sync.

## Terminal

The default viewer needs an interactive terminal. Use `-html` or `-json` for
redirected output.

| Keys | Action |
| --- | --- |
| `j` / `k` or ↓ / ↑ | Move one display row |
| `]` / `[` | Jump to the next or previous fold start |
| Enter or Space | Toggle the selected fold, including from its expanded rows |
| `e` / `c` | Expand or collapse all folds |
| `/`, then Enter | Search all files, including folded code and previews |
| `n` / `N` | With results, jump to the next or previous match |
| `n` / `p` | With no results, jump to the next or previous file |
| `?` | Show shortcuts. Scroll with ↑ / ↓ and close with `?` or Esc |
| Page Down / Page Up or Ctrl-F / Ctrl-B | Move one page |
| `g` / `G` or Home / End | Jump to the beginning or end |
| `h` / `l` or ← / → | Pan diff lines. Folded previews stay wrapped |
| Esc | Cancel typing, clear results or close help. From the main view, quit |
| `q` or Ctrl-C | Quit from the main view |

Try `/deferred.trim()` and press Enter. The viewer opens the matching fold and
highlights the text. Search starts at the cursor and wraps across files. It
matches literal text on a single line, ignoring case. Use Backspace to edit,
Ctrl-U to clear the prompt or Esc to cancel. While results are active, `p` also
goes to the previous match. Clear the search with Esc to restore file
navigation. Folds you opened stay open.

`▸` marks a folded section, `▾` an open one. `!` marks a suggested security
or performance review focus, not a finding.

## Browser and CI

```sh
mkdir -p bin
go run ./cmd/crumb-viewer -html cmd/crumb/testdata/search.crumb.diff \
  > bin/search.html
go run ./cmd/crumb-viewer -web cmd/crumb/testdata/search.crumb.diff
```

Open the exported HTML directly or publish it as a static artifact. Both the
standalone page and the local server include the full diff. Their interactive
controls require a browser with ECMAScript 2024 support, including
`Map.groupBy`. The viewer runs directly in the browser without a
build step for JavaScript.

The HTML template, CSS and JavaScript use
[0BSD](../internal/viewer/web/LICENSE). Both `-html` and `-web` include the
licence in the page source under `crumb-viewer-license`. The licence covers the
viewer assets only. Before sharing an export, check that you can share the
review and the full patch, including folded code. The Go command and server use
[AGPL-3.0-only](../LICENSE).

### Move between files

The sidebar groups changed files by folder. Opening or closing a folder only
shows or hides its links. It leaves the files, code folds and saved review
state untouched. Select a filename to open the file and jump to it. The diff
stays in patch order.

Type a filename or part of a path in **Filter files** to narrow the tree. For
example, `src/` shows matching paths and `.tsx` finds files containing that
extension. Matching ignores case. Press Enter to open the first match. While
filtering, folders expand to show matches and toggling them affects only the
sidebar. Filtering leaves the diff, its search results and saved file choices
alone. Click **×** or press Esc in the field to restore the full tree.

Click a file heading to close or reopen just that file. **Collapse files**
gives you a list of headings and change counts. **Expand files** reopens all
files with their previous folds intact.

Sidebar links follow the file path across refreshes. For example, a link to
`guide.md` still works if another file moves ahead of it or its diff changes.
Renaming a file changes its link. If a path appears more than once, the links
distinguish occurrences in patch order.

Click a preview or focus it and press Enter to see the original lines. **Expand
folds** opens all files and their original lines. **Collapse folds** brings
back the previews and leaves closed files closed.

### Resume a review

The browser remembers which files you closed and which folds you opened, even
inside a closed file. If a file's diff changes, that file reopens with its
folds collapsed. Other files keep their state, even if they move in the list.
For example, expand the first preview in `Search.tsx` and close `guide.md`. If
only `guide.md` changes in the next review, it reopens and the first preview in
`Search.tsx` stays expanded.

On page load, a folder starts closed only if every file beneath it, including
files in subfolders, was restored as closed. New or changed files start open
along with their parent folders. After loading, file headings and the bulk file
controls leave the tree alone. Folder choices aren't saved. Jumping to a search
result or following a direct link reveals the file in the tree.

With JavaScript enabled, CRUMB saves path and diff hashes, file state and
expanded row ranges in `localStorage`. It doesn't save filenames or patch text
there. Reviews in the same browser on the same site and port share these
choices. If storage is blocked or full, the controls still work but changes may
not persist. Browsers may restrict storage for HTML opened directly from disk.

### Search the whole diff

Press `/`, Ctrl-F or Cmd-F to focus **Find in diff**. Type a word or phrase to
search file paths, previews, metadata and original lines, including deletions
and folded code. Matches are literal and case-insensitive. A
query cannot span source lines.

The sidebar shows the number of matches in each file. Press Enter or click ↓
for the next match. Press Shift-Enter or click ↑ to go back. Navigation
wraps. The viewer reveals the matching preview or original line automatically.
Click **×** in **Find in diff** or press Esc there to clear the query and
highlights. The file filter stays in place.

### Large reviews

With JavaScript enabled the viewer keeps the review text in memory and creates
line elements only near the viewport, even inside a single large hunk. This
limits the number of elements on the page. Loading and searching still depend
on the size of the full patch. Use the viewer's search for offscreen lines. To
copy the entire patch, use the original file or the server's **Raw diff** link.

With JavaScript disabled the page shows a plain diff with native expandable
files and previews. Search across closed files, syntax colours and on-demand
rendering require JavaScript.

### Local server

`-web` prints a loopback URL. It also serves the unannotated patch at
`/raw.diff` and structured review at `/review.json`.

Leave `crumb-viewer -web review.crumb.diff` running while you regenerate the
review with `crumb -staged -o review.crumb.diff` in another terminal. Refresh
the browser to see the new diff. The page and both download links check the
file on each request. The server reuses the cached review while the file
identity, size and modification time stay the same. An in-place edit that
preserves all three can go undetected.

Piped input (`-web -`) stays fixed for the life of the server. To update a
standalone `-html` export, generate it again.

The viewer remembers the last port in `crumb/viewer-port` under your user cache
directory. On the next `-web` run, it tries that port first. If the port is
unavailable or the cache is missing or unreadable, it picks a free port. Use
`-port 8080` to require that exact port. A successful run also remembers it for
next time. Stop the server with Ctrl-C.

## Other integrations

`-json` exports the decoded review, including the original previews, diff rows
and group membership.
