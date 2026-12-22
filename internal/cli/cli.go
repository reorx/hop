// Package cli runs the commands people give with ssh hop <command>.
//
// Only Request and the signatures are final. Run is a placeholder until step 3
// of the plan implements it.
package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/reorx/hop/internal/ops"
)

// Exit codes of ssh hop.
const (
	ExitOK     = 0
	ExitFailed = 1
	ExitUsage  = 2
)

// Request is one command of an authenticated person.
type Request struct {
	PersonID int64
	Person   string
	Line     string // as ssh sent it, quotes already lost; empty for plain ssh hop
	TTY      bool   // if set, Stdout and Stderr already turn \n into \r\n
	Stdin    io.Reader
	Stdout   io.Writer
	Stderr   io.Writer
}

type CLI struct {
	ops *ops.Ops
}

func New(o *ops.Ops) *CLI { return &CLI{ops: o} }

// Run executes the command and returns its exit code.
func (c *CLI) Run(ctx context.Context, r Request) int {
	fmt.Fprintln(r.Stderr, "ssh hop 的命令还没有实现")
	return ExitFailed
}
