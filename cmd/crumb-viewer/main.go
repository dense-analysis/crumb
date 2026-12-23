package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/dense-analysis/crumb/internal/grammarfiles"
	"github.com/dense-analysis/crumb/internal/review"
	"github.com/dense-analysis/crumb/internal/version"
	"github.com/dense-analysis/crumb/internal/viewer"
)

// main runs the viewer until completion or interruption and reports errors on stderr.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "crumb-viewer:", err)
		os.Exit(1)
	}
}

// run opens the requested viewer or writes a standalone export to stdout.
func run(ctx context.Context) error {
	port := flag.Int("port", 0, "local web port (0 tries the last port, then picks a free one)")
	web := flag.Bool("web", false, "serve the local browser viewer")
	asJSON := flag.Bool("json", false, "write review JSON to stdout")
	asHTML := flag.Bool("html", false, "write a standalone HTML file to stdout")
	showVersion := flag.Bool("version", false, "print the CRUMB release version")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: crumb-viewer [options] <review.diff | ->")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *showVersion {
		fmt.Println(version.String())
		return nil
	}
	serve := *web || *port != 0
	if err := validateView(*port, *asJSON, *asHTML, serve); err != nil {
		return err
	}

	if err := grammarfiles.Configure(); err != nil {
		return err
	}
	filename := flag.Arg(0)
	if serve {
		return viewer.Serve(ctx, *port, filename, os.Stdin)
	}
	result, _, err := viewer.Read(filename, os.Stdin)
	if err != nil {
		return err
	}
	if *asJSON {
		return review.WriteJSON(os.Stdout, result)
	}
	if *asHTML {
		return viewer.WriteHTML(os.Stdout, result)
	}
	return viewer.Terminal(ctx, result)
}

// validateView requires a single input and at most one output mode.
func validateView(port int, asJSON, asHTML, serve bool) error {
	if flag.NArg() != 1 {
		return fmt.Errorf("supply a review file or - for stdin")
	}
	if port < 0 || port > 65535 {
		return fmt.Errorf("port must be between 0 and 65535")
	}
	formats := 0
	for _, selected := range []bool{asJSON, asHTML, serve} {
		if selected {
			formats++
		}
	}
	if formats > 1 {
		return fmt.Errorf("choose one of -web, -json, or -html")
	}
	return nil
}
