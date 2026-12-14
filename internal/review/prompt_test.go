package review

import (
	"bytes"
	"strings"
	"testing"
)

// TestPromptPaths checks instructions, reusable templates and agent configuration on either side of a rename.
func TestPromptPaths(t *testing.T) {
	for _, name := range []string{
		"AGENTS.md", "src/Agents.override.MD", "CLAUDE.md", "src/.claude/CLAUDE.local.md",
		"GEMINI.md", "SKILL.md", "QWEN.md", "REVIEW.md", "SOUL.md", "instructions.md",
		".github/copilot-instructions.md", ".github/agents/helper.md", "lint.instructions.md",
		"review.agent.md", "apply.chatmode.md", "help.prompt.md", "diff.prompt.yml",
		".cursorrules", ".windsurfrules", ".clinerules", ".roorules-debug", ".rules",
		"pkg/.cursor/rules/go.mdc", ".claude/rules/nested/go.md", ".claude/commands/check.md",
		"sub/.claude/agents/audit.md", ".clinerules/style.md", ".roo/rules-code/check.md",
		".kiro/steering/project.md", ".windsurf/workflows/start.md", ".amazonq/rules/test.md",
		".opencode/commands/review.md", ".continue/rules/go.md", ".junie/guidelines.md",
		".codex/agents/reviewer.toml", ".gemini/system.md", ".gemini/commands/review.toml",
		".gitlab/duo/chat-rules.md", "sub\\.CURSOR\\rules\\review.md",
		"prompts/summarize/system.j2", "src/prompt/template.hbs", "agent/system_prompt.txt",
		"cmd/crumb/prompts.go", "review-prompt.yaml", "tasks.prompt", "qa.prompty", "review.poml",
	} {
		for _, f := range []File{
			{NewPath: name},
			{OldPath: name},
			{OldPath: name, NewPath: "notes.md"},
			{OldPath: "notes.md", NewPath: name},
		} {
			if !f.IsPrompt() {
				t.Errorf("unrecognized prompt in %q -> %q", f.OldPath, f.NewPath)
			}
		}
	}
}

// TestPromptBoundaries keeps unrelated files eligible even when a path contains similar words.
func TestPromptBoundaries(t *testing.T) {
	for _, name := range []string{
		"doc/guide.md", "AGENTS.md.bak", "docs/agents-guide.md", "src/agent.go",
		"docs/claude-setup.md", "src/prompter.go", "unprompted.md", "docs/prompting.md",
		"docs/rules/check.md", "commands/build.go", ".github/workflows/test.yml",
		"other.claude/rules/file.md", ".cursor/ruleset/go.md", "misc/config.toml",
	} {
		if (File{OldPath: name, NewPath: name}).IsPrompt() {
			t.Errorf("unexpected prompt %q", name)
		}
	}
}

// savedPrompt creates a review with a prompt group spanning the requested number of hunks.
func savedPrompt(t *testing.T, count int) ([]byte, string) {
	t.Helper()
	const patch = "--- a/AGENTS.md\n+++ b/notes.md\n@@ -1 +1 @@\n-old\n+new\n" +
		"@@ -8 +8 @@\n-before\n+after\n" + ownPatch
	files, err := ParseDiff([]byte(patch))
	if err != nil {
		t.Fatal(err)
	}
	files[0].Hunks[0].Group = &Group{Count: count, Brief: "Hide both instructions."}
	files[0].Hunks[0].Blocks[0].Brief = "Hide prose."
	files[0].Hunks[1].Blocks[0].Replacement = "hide()"
	files[1].Hunks[0].Blocks[0].Brief = "Ordinary documentation."
	var buf bytes.Buffer
	if err := WriteArtifact(&buf, Review{Files: files, Title: "Saved review"}, []byte(patch)); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes(), patch
}

// TestSavedPromptFolds exposes every row of renamed and grouped prompts while retaining neighboring folds.
func TestSavedPromptFolds(t *testing.T) {
	artifact, patch := savedPrompt(t, 2)
	got, raw, err := ReadArtifact(artifact, "")
	if err != nil || string(raw) != patch || got.Title != "Saved review" {
		t.Fatalf("lost patch or metadata: %v", err)
	}
	if sections := got.Files[0].Sections(); len(sections) != 2 || sections[0].IsBrief || sections[1].IsBrief {
		t.Fatalf("saved prompt was folded: %+v", sections)
	}
	if !got.Files[1].Sections()[0].IsBrief {
		t.Fatal("lost an unrelated fold")
	}
}

// TestInvalidPromptGroup ensures a discarded prompt preview cannot bypass artifact validation.
func TestInvalidPromptGroup(t *testing.T) {
	artifact, _ := savedPrompt(t, 3)
	if _, _, err := ReadArtifact(artifact, ""); err == nil || !strings.Contains(err.Error(), "hunk group") {
		t.Fatalf("discarding previews bypassed validation: %v", err)
	}
}
