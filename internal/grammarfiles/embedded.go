//go:build !grammar_blobs_external

package grammarfiles

// Configure leaves the built-in grammars in place for standalone executables.
func Configure() error { return nil }
