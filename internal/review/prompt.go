package review

import (
	"path"
	"regexp"
	"strings"
)

// IsPrompt reports whether either side of a change names a file that can instruct an agent.
func (f File) IsPrompt() bool {
	return promptPath(f.OldPath) || f.NewPath != f.OldPath && promptPath(f.NewPath)
}

// Match prompt as a separate word in names like system_prompt.txt and review.prompt.yml.
var promptWord = regexp.MustCompile(`(^|[._ -])prompts?([._ -]|$)`)

// promptPath matches repository-relative names without consulting the working tree.
func promptPath(name string) bool {
	if name == "" {
		return false
	}
	name = path.Clean(strings.ToLower(strings.ReplaceAll(name, `\`, "/")))
	dir, base := path.Split(name)
	if instructionName(base) || promptWord.MatchString(base) {
		return true
	}
	parent := ""
	for part := range strings.SplitSeq(strings.TrimSuffix(dir, "/"), "/") {
		if promptDirectory(parent, part) {
			return true
		}
		parent = part
	}
	return agentConfig(parent, base)
}

// instructionName recognizes instruction entry points and reusable prompt formats at any depth.
func instructionName(base string) bool {
	switch base {
	case "agents.md", "agents.override.md", "agents.local.md", "agent.md", "skill.md",
		"claude.md", "claude.local.md", "gemini.md", "qwen.md", "grok.md", "codex.md",
		"copilot-instructions.md", "instructions.md", "instructions.txt", "review.md", "conventions.md",
		"crush.md", "droid.md", "opencode.md", "llms.txt", "llms-full.txt",
		"soul.md", "identity.md", "heartbeat.md", "bootstrap.md", "memory.md", "user.md", "tools.md",
		".cursorrules", ".windsurfrules", ".clinerules", ".roorules", ".roomodes",
		".kilocoderules", ".continuerules", ".goosehints", ".rules",
		"opencode.json", "opencode.jsonc", "promptfooconfig.yaml", "promptfooconfig.yml":
		return true
	}
	for _, suffix := range []string{".instructions.md", ".agent.md", ".chatmode.md", ".prompty", ".poml", ".mdc"} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	return strings.HasPrefix(base, ".roorules-")
}

// promptDirectory recognizes dedicated prompt trees and tool-specific rule or command directories.
func promptDirectory(parent, dir string) bool {
	switch dir {
	case "prompt", "prompts", ".prompts", "system-prompts", "system_prompts",
		".clinerules", ".kilocoderules", ".roorules":
		return true
	}
	switch parent + "/" + dir {
	case ".github/instructions", ".github/agents", ".github/chatmodes", ".github/skills",
		".claude/agents", ".claude/commands", ".claude/rules", ".claude/skills", ".claude/output-styles",
		".codex/agents", ".codex/skills", ".gemini/commands", ".gemini/agents", ".gemini/skills",
		".agent/rules", ".agent/skills", ".agent/workflows", ".agents/rules", ".agents/skills", ".agents/workflows",
		".cursor/rules", ".cursor/commands", ".cursor/agents", ".windsurf/rules", ".windsurf/workflows",
		".devin/rules", ".cline/rules", ".continue/rules", ".kiro/steering", ".kiro/agents", ".factory/droids",
		".amazonq/rules", ".junie/rules", ".aiassistant/rules", ".opencode/agents", ".opencode/commands",
		".opencode/agent", ".opencode/command", ".roo/rules", ".kilocode/rules":
		return true
	}
	return parent == ".roo" && strings.HasPrefix(dir, "rules-")
}

// agentConfig matches tool-specific instructions whose bare filenames are common in ordinary projects.
func agentConfig(dir, base string) bool {
	switch dir + "/" + base {
	case ".codex/config.toml", ".gemini/system.md", ".junie/guidelines.md", ".junie/playbook.md",
		".devin/global_rules.md", "duo/chat-rules.md", ".claude/settings.json", ".claude/settings.local.json":
		return true
	}
	return false
}
