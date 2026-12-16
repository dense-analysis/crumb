package review

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Artifact holds serialized review input, which may include hunk annotations.
type Artifact []byte

// Patch holds the original unified diff without review annotations.
type Patch []byte

const annotationMarker = "\t# CRUMB "
const artifactVersion = "1"
const hunkMarker = annotationMarker + artifactVersion + " "
const annotationName = "CRUMB " + artifactVersion + " annotation"

// annotation stores the decision for a run of consecutive hunk rows.
type annotation struct {
	Open    OpenReason // Reason for leaving the block visible, if recorded.
	Size    int        // Number of original rows consumed, including context.
	Preview            // Saved text and review hint.
}

// WriteJSON writes an indented JSON representation of the review.
func WriteJSON(w io.Writer, result Review) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}

// IsArtifact reports whether the input contains a recognized annotation marker.
func IsArtifact(input []byte) bool {
	return bytes.Contains(input, []byte(annotationMarker))
}

// WriteArtifact writes the annotated patch to a single destination.
func WriteArtifact(w io.Writer, result Review, patch Patch) error {
	data, err := EncodeArtifact(result, patch)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// EncodeArtifact preserves the original diff rows and annotates only the optional section after the closing @@.
func EncodeArtifact(result Review, patch Patch) (Artifact, error) {
	lines := bytes.Split(patch, []byte("\n"))
	meta := &packedReview{sha256.Sum256(patch), result}
	var encoder hunkEncoder
	for _, f := range result.Files {
		for _, h := range f.Hunks {
			a := packedHunk{Group: h.Group, Review: meta, Blocks: h.annotations()}
			meta = nil
			if a.Blocks == nil && a.Group == nil && a.Review == nil {
				continue
			}
			data, err := encoder.encode(a)
			if err != nil {
				return nil, err
			}
			line := lines[h.headerLine]
			header := bytes.TrimSuffix(line, []byte("\r"))
			annotated := append([]byte(string(header)+hunkMarker), data...)
			lines[h.headerLine] = append(annotated, line[len(header):]...)
		}
	}
	return bytes.Join(lines, []byte("\n")), nil
}

// annotations returns the saved block decisions, omitting a single unannotated block.
func (h Hunk) annotations() []annotation {
	if len(h.Blocks) == 1 {
		b := h.Blocks[0]
		if b.Preview == (Preview{}) && b.Open == 0 {
			return nil
		}
	}
	var blocks []annotation
	for _, b := range h.Blocks {
		blocks = append(blocks, annotation{b.Open, len(b.Lines), b.Preview})
	}
	return blocks
}

// ReadArtifact decodes a CRUMB review or plain unified diff and returns the original patch bytes.
func ReadArtifact(input Artifact, title string) (Review, Patch, error) {
	files, err := ParseDiff(Patch(input))
	if err != nil {
		return Review{}, nil, err
	}
	result := Review{Title: title, Files: files}
	if !IsArtifact(input) {
		return result, Patch(input), nil
	}
	lines := bytes.Split(input, []byte("\n"))
	meta, err := restoreAnnotations(lines, files)
	if err != nil {
		return Review{}, nil, err
	}
	raw := bytes.Join(lines, []byte("\n"))
	if meta == nil {
		return result, raw, nil
	}
	if meta.Digest != sha256.Sum256(raw) {
		return Review{}, nil, errors.New("CRUMB artifact patch digest does not match")
	}
	meta.Files = files
	return meta.Review, raw, nil
}

// restoreAnnotations restores previews and removes their encoded metadata from patch headers.
func restoreAnnotations(lines [][]byte, files []File) (*packedReview, error) {
	var meta *packedReview
	for _, f := range files {
		groupEnd := 0
		prompt := f.IsPrompt()
		for i := range f.Hunks {
			h := &f.Hunks[i]
			line := lines[h.headerLine]
			header, version, payload := splitAnnotation(line)
			if version == "" {
				continue
			}
			if version != artifactVersion {
				return nil, fmt.Errorf("unsupported CRUMB hunk version %q", version)
			}
			a, err := decodePackedHunk(payload)
			if err != nil {
				return nil, err
			}
			if a.Review != nil {
				if meta != nil {
					return nil, errors.New("duplicate CRUMB review metadata")
				}
				meta = a.Review
			}
			h.restoreHeader(lines, header)
			original := h.Blocks
			if err := applyAnnotation(h, a, i, len(f.Hunks), &groupEnd, IsDocumentation(f.Path())); err != nil {
				return nil, err
			}
			// Discard prompt folds only after validating their row counts and group boundaries.
			if prompt {
				h.Blocks, h.Group = original, nil
			}
		}
	}
	return meta, nil
}

// restoreHeader removes the annotation while preserving the original line ending in the patch.
func (h *Hunk) restoreHeader(lines [][]byte, header []byte) {
	h.Header = string(header)
	if bytes.HasSuffix(lines[h.headerLine], []byte("\r")) {
		header = append(bytes.Clone(header), '\r')
	}
	lines[h.headerLine] = header
}

// splitAnnotation separates the annotation version and payload from the original header.
func splitAnnotation(line []byte) (header []byte, version string, payload []byte) {
	offset := bytes.LastIndex(line, []byte(annotationMarker))
	if offset < 0 {
		return line, "", nil
	}
	data := bytes.TrimSuffix(line[offset+len(annotationMarker):], []byte("\r"))
	tag, body, found := bytes.Cut(data, []byte(" "))
	if !found || len(tag) == 0 || len(bytes.Trim(tag, "0123456789")) != 0 {
		return line, "", nil
	}
	return line[:offset], string(tag), body
}

// applyAnnotation restores block decisions on a hunk and advances the group boundary when needed.
func applyAnnotation(h *Hunk, a *packedHunk, index, hunks int, groupEnd *int, docs bool) error {
	if a.Blocks != nil {
		blocks, err := a.restoreBlocks(h.Blocks[0].Lines, docs)
		if err != nil {
			return err
		}
		h.Blocks = blocks
	}
	g := a.Group
	if g == nil {
		return nil
	}
	if index < *groupEnd || !g.fits(hunks-index) {
		return errors.New("invalid CRUMB artifact hunk group")
	}
	if !docs || g.Replacement != "" {
		g.Brief = ""
	}
	if g.Replacement != "" || g.Brief != "" {
		*groupEnd = index + g.Count
		h.Group = g
	}
	return nil
}

// fits reports whether a nonempty group preview covers at least two remaining hunks in the file.
func (g Group) fits(remaining int) bool {
	return g.Count >= 2 && g.Count <= remaining && (g.Brief != "" || g.Replacement != "")
}

// restoreBlocks partitions original lines according to the saved decisions without changing source.
func (a *packedHunk) restoreBlocks(lines []Line, docs bool) ([]Block, error) {
	mismatch := errors.New("CRUMB annotation rows do not cover the original hunk")
	var blocks []Block
	for _, b := range a.Blocks {
		if b.Size <= 0 || b.Size > len(lines) {
			return nil, mismatch
		}
		if !docs || b.Replacement != "" {
			b.Brief = ""
		}
		blocks = append(blocks, Block{Open: b.Open, Preview: b.Preview, Lines: lines[:b.Size]})
		lines = lines[b.Size:]
	}
	if len(lines) != 0 {
		return nil, mismatch
	}
	return blocks, nil
}
