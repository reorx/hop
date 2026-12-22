// Command hop runs on the server. Everything people do from their own computers
// goes through ssh hop instead, see internal/cli.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
)

// command is one subcommand. Each has its own file, which registers it from init().
type command struct {
	name    string
	summary string
	// run gets the arguments after the name. Its context ends on SIGINT and SIGTERM.
	run func(ctx context.Context, args []string, out io.Writer) error
}

var commands = map[string]command{}

func register(c command) { commands[c.name] = c }

// usageError is a mistake in the command line. It exits with 2 instead of 1.
type usageError struct{ message string }

func (e usageError) Error() string { return e.message }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second signal kills
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	err := dispatch(ctx, args, stdout)
	var usage usageError
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp): // the help is already printed
		return 0
	case errors.As(err, &usage):
		fmt.Fprintln(stderr, usage.message)
		return 2
	}
	fmt.Fprintln(stderr, "hop:", err)
	return 1
}

func dispatch(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return usageError{overview()}
	}
	switch args[0] {
	case "help", "-h", "--help":
		if len(args) == 1 {
			_, err := fmt.Fprintln(out, overview())
			return err
		}
		args = []string{args[1], "-h"}
	}
	c, ok := commands[args[0]]
	if !ok {
		return usageError{fmt.Sprintf("没有 %q 这个命令。\n\n%s", args[0], overview())}
	}
	return c.run(ctx, args[1:], out)
}

func overview() string {
	var b strings.Builder
	b.WriteString("用法：hop <命令> [参数]\n\n命令：\n")
	for _, name := range slices.Sorted(maps.Keys(commands)) {
		fmt.Fprintf(&b, "  %-9s %s\n", name, commands[name].summary)
	}
	b.WriteString("\n执行 hop <命令> -h 查看它的参数。")
	return b.String()
}
