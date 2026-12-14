# Annotated unified diffs

A `.crumb.diff` is a two-way unified patch. CRUMB appends annotations to the
optional heading after a hunk header's closing `@@`. Ordinary patch tools see
the original line ranges and patch body. See
[a complete example](../cmd/crumb/testdata/search.crumb.diff).

## Header suffix

```text
@@ -old,count +new,count @@ original heading<TAB># CRUMB 1 <codec><payload>
```

`<TAB>` is a single tab byte. The `1` in `# CRUMB 1` identifies the annotation
format. The codec is `b` for CBOR or `z` for raw DEFLATE-compressed CBOR. The
payload is unpadded URL-safe Base64 of those bytes. The writer tries
compression for data of at least 96 bytes and uses it only when smaller.
Decoded CBOR per header is limited to 1 MiB, 64 entries per map and 16 levels
of nesting. Use definite lengths, unique unsigned integer keys, valid UTF-8
text and no tags.

The first hunk carries review metadata. A later hunk with no folds or grouping
usually has no suffix. A patch without hunks has nowhere to store review
metadata and passes through unchanged.

## CBOR maps

Optional fields can be absent. Readers skip unknown keys after checking that
their values obey the same limits.

Map|`0`|`1`|`2`|`3`|`4`
---|---|---|---|---|---
Hunk|Block array|Group|Review metadata|—|—
Block|Diff row count|Prose brief|Replacement code|Focus|Reason left open
Group|Hunk count|Prose brief|Replacement code|Focus|—
Review metadata|32-byte SHA-256 digest|Title|Model ID|Notice|Completion status

- Blocks consume consecutive patch rows in order, including context, and must
  cover the entire hunk. The `\ No newline at end of file` marker belongs to
  the preceding row. An omitted block array means one original block.
- A block without a preview stays open. A generated fold uses code for source
  or prose for documentation. Focus is an optional `security` or `performance`
  hint.
- The optional reason records a deliberate keep (`1`) or a gap after coverage
  checks (`2`). Both can be reused by
  [incremental reviews](generating-reviews.md#update-a-review).
- Completion status controls reuse of visible changes without a recorded
  decision. CRUMB reuses them when the status is complete (`1`) and retries
  them when the status is incomplete (`2`) or absent. The model ID and notice
  have no effect on this decision.
- A group starts at the owning hunk and spans at least two consecutive hunks in
  the same file. Groups cannot overlap. Expansion uses the member hunks'
  original headers and rows.

## Recovery and compatibility

The reader removes the suffixes, preserving original headings and line endings,
and verifies the digest against the recovered patch when metadata is present.
The digest checks patch bytes, **not** the accuracy, origin, or integrity of
the previews themselves. Inspect original rows before making review decisions.

CRUMB writes version 1 hunk annotations. The viewer accepts annotated patches
and plain unified diffs. Readers reject unsupported versions and codecs. New
optional keys can extend the format, but changing an existing key's meaning
requires a new version.
