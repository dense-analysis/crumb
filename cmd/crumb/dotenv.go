package main

import (
	"flag"
	"path"
	"strings"

	"github.com/dense-analysis/crumb/internal/provider"
)

// isDotenv recognizes the reserved settings filename with either path separator.
func isDotenv(filename string) bool {
	return strings.EqualFold(path.Base(strings.ReplaceAll(filename, `\`, "/")), ".env")
}

// generatorOptions applies explicitly supplied flags, including empty ones, over process and file defaults.
func generatorOptions(flags *flag.FlagSet, file provider.GeneratorSettings) provider.GeneratorSettings {
	settings := file.WithEnvironment()
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "model":
			settings.Model = f.Value.String()
		case "base-url":
			settings.BaseURL = f.Value.String()
		case "reasoning-effort":
			settings.ReasoningEffort = f.Value.String()
		}
	})
	return settings
}
