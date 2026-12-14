package review

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const ownPatch = `diff --git a/message.txt b/message.txt
--- a/message.txt
+++ b/message.txt
@@ -1 +1 @@
-before
+after
`

// TestArtifactWorksAsUnifiedPatch checks that ordinary patch tools can apply a review with
// annotations.
func TestArtifactWorksAsUnifiedPatch(t *testing.T) {
	var artifact bytes.Buffer
	files, err := ParseDiff([]byte(ownPatch))
	if err != nil {
		t.Fatal(err)
	}
	files[0].Hunks[0].Blocks[0].Brief = "Update the message."
	if err := WriteArtifact(&artifact, Review{Files: files}, []byte(ownPatch)); err != nil {
		t.Fatal(err)
	}

	checkPatchTools(t, artifact.Bytes())

	decoded, raw, err := ReadArtifact(artifact.Bytes(), "")
	if err != nil || string(raw) != ownPatch || decoded.Files[0].Sections()[0].Label != "Update the message." {
		t.Fatalf("artifact did not round trip: %v", err)
	}
	bad := bytes.Replace(artifact.Bytes(), []byte("+after\n"), []byte("+other\n"), 1)
	if _, _, err := ReadArtifact(bad, ""); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("modified patch accepted: %v", err)
	}
}

// TestArtifactRejectsGroupCrossingFiles verifies that a group cannot extend into another file.
func TestArtifactRejectsGroupCrossingFiles(t *testing.T) {
	raw := []byte(ownPatch + strings.ReplaceAll(ownPatch, "message.txt", "second.txt"))
	files, err := ParseDiff(raw)
	if err != nil {
		t.Fatal(err)
	}
	files[0].Hunks[0].Group = &Group{Count: 2, Brief: "Invalid group"}
	var artifact bytes.Buffer
	if err := WriteArtifact(&artifact, Review{Files: files}, raw); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadArtifact(artifact.Bytes(), ""); err == nil {
		t.Fatal("viewer accepted a group crossing files")
	}
}

// TestAnnotationRestoresHunkLabelAndOriginalBytes checks that decoding restores the original
// section text and patch bytes.
func TestAnnotationRestoresHunkLabelAndOriginalBytes(t *testing.T) {
	const heading = "@@ -1 +1 @@ function read()"
	raw := []byte(strings.ReplaceAll(strings.ReplaceAll(ownPatch, "@@ -1 +1 @@", heading), "\n", "\r\n"))
	files, err := ParseDiff(raw)
	if err != nil {
		t.Fatal(err)
	}
	const replacement = "class SomeModel:\n    name: str"
	files[0].Hunks[0].Blocks[0].Replacement = replacement
	var artifact bytes.Buffer
	if err := WriteArtifact(&artifact, Review{Files: files}, raw); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(artifact.Bytes(), []byte("diff --git ")) ||
		!bytes.Contains(artifact.Bytes(), []byte(heading+"\t# CRUMB 1 ")) ||
		bytes.Contains(artifact.Bytes(), []byte("class SomeModel")) {
		t.Fatalf("expected metadata only in the optional hunk header text: %s", artifact.Bytes())
	}
	result, original, err := ReadArtifact(artifact.Bytes(), "")
	if err != nil {
		t.Fatal(err)
	}
	hunk := result.Files[0].Hunks[0]
	if !bytes.Equal(original, raw) || hunk.Header != heading || hunk.Blocks[0].Replacement != replacement {
		t.Fatal("patch header, original bytes, or multiline replacement changed")
	}
}

// TestPlainPatchPreservesPreamble checks that text before a diff is ordinary patch content.
func TestPlainPatchPreservesPreamble(t *testing.T) {
	input := []byte("# CRUMB review notes\n" + ownPatch)
	if IsArtifact(input) {
		t.Fatal("a comment before the patch was mistaken for a hunk annotation")
	}
	result, raw, err := ReadArtifact(input, "Example")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, input) || result.Title != "Example" {
		t.Fatal("plain patch bytes or supplied title changed")
	}
}

// TestUnsupportedHunkVersions checks that the reader rejects unknown versions before decoding the payload.
func TestUnsupportedHunkVersions(t *testing.T) {
	const heading = "@@ -1 +1 @@"
	for _, version := range []string{"0", "2", "3", "4"} {
		header := heading + annotationMarker + version + " {}"
		patch := strings.Replace(ownPatch, heading, header, 1)
		_, _, err := ReadArtifact([]byte(patch), "")
		if err == nil || !strings.Contains(err.Error(), "unsupported CRUMB hunk version") {
			t.Errorf("expected unsupported version error for %s, got %v", version, err)
		}
	}
}

// TestPackedAnnotationsChooseCompactEncoding checks the encoding chosen for compact and
// repetitive annotations.
func TestPackedAnnotationsChooseCompactEncoding(t *testing.T) {
	var encoder hunkEncoder
	// Check codec selection for short and repetitive previews.
	for _, tc := range []struct {
		replacement string // Code preview to encode and recover.
		codec       byte   // Expected marker for plain or compressed CBOR.
	}{
		{"return render(x)", 'b'},
		{strings.Repeat("    fields.append(build_field(name))\n", 40), 'z'},
	} {
		blocks := []annotation{{Size: 2, Preview: Preview{Replacement: tc.replacement}}}
		data, err := encoder.encode(packedHunk{Blocks: blocks})
		if err != nil {
			t.Fatal(err)
		}
		if data[0] != tc.codec {
			t.Fatalf("got codec %c, want %c", data[0], tc.codec)
		}
		if tc.codec == 'z' && len(data) >= len(tc.replacement) {
			t.Fatal("compressed annotation was larger than the repetitive source")
		}
		got, err := decodePackedHunk(data)
		if err != nil || len(got.Blocks) != 1 || got.Blocks[0] != blocks[0] {
			t.Fatalf("annotation did not round trip: %v", err)
		}
	}
}

// TestPackedAnnotationCompatibilityAndLimits checks compatibility and rejects malformed or
// oversized annotation payloads.
func TestPackedAnnotationCompatibilityAndLimits(t *testing.T) {
	// Integer key 9 is an optional extension unknown to this reader.
	data := base64.RawURLEncoding.AppendEncode([]byte{'b'}, []byte{0xa1, 0x09, 0xf5})
	if _, err := decodePackedHunk(data); err != nil {
		t.Fatalf("unknown optional key prevented decoding: %v", err)
	}
	var compressed bytes.Buffer
	w, err := flate.NewWriter(&compressed, flate.BestSpeed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(bytes.Repeat([]byte{'x'}, maxAnnotationSize+1)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data = base64.RawURLEncoding.AppendEncode([]byte{'z'}, compressed.Bytes())
	if _, err := decodePackedHunk(data); err == nil || !strings.Contains(err.Error(), "oversized") {
		t.Fatalf("oversized annotation accepted: %v", err)
	}
}

// checkPatchTools verifies that installed patch tools accept the annotated diff.
func checkPatchTools(t *testing.T, patch []byte) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "message.txt"), []byte("before\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"git", "apply", "--check", "-"}, {"patch", "--dry-run", "-p1"}} {
		t.Run(args[0], func(t *testing.T) {
			if _, err := exec.LookPath(args[0]); err != nil {
				t.Skip(err)
			}
			cmd := exec.Command(args[0], args[1:]...)
			cmd.Dir = dir
			cmd.Stdin = bytes.NewReader(patch)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", args[0], err, output)
			}
		})
	}
}
