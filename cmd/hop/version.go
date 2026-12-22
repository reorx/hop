package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/reorx/hop/internal/version"
)

func init() {
	register(command{name: "version", summary: "显示版本号", run: runVersion})
}

func runVersion(_ context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	if _, err := parseFlags(fs, args, out, "显示版本号。"); err != nil {
		return err
	}
	_, err := fmt.Fprintln(out, version.Version)
	return err
}
