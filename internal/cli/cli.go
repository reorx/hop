// Package cli runs the commands people give with ssh hop <command>. It only knows
// how to read the command line and how to show things; what happens is up to ops.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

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

// result is what a command has to say if it succeeds.
type result struct {
	text string
	json any    // of commands that have --json
	note string // for people even if the output goes into a file; it goes to stderr
}

// Run executes the command and returns its exit code.
func (c *CLI) Run(ctx context.Context, r Request) int {
	admin, err := c.ops.IsAdmin(ctx, r.PersonID)
	p, cmd, mistake := understand(r.Line, !admin)
	if err == nil {
		err = mistake
	}
	var out result
	if err == nil {
		out, err = cmd.run(c, ctx, call{Request: r, parsed: p, member: !admin})
		if _, removed := c.ops.IsAdmin(ctx, r.PersonID); errors.Is(err, ops.ErrNotAllowed) && removed == nil {
			err = &notAllowedError{cmd.name} // an administrator until a moment ago
		}
	}
	if err != nil {
		return fail(ctx, r, p, cmd, err)
	}
	if p.has("json") {
		writeJSON(r.Stdout, out.json)
	} else {
		io.WriteString(r.Stdout, out.text)
	}
	io.WriteString(r.Stderr, out.note)
	return ExitOK
}

// call is what a command gets to do its work.
type call struct {
	Request
	parsed
	member bool // or else an administrator. For words only: ops decides what is allowed
}

// understand finds the command of a line and checks its arguments, unless it is
// not for a member. Nothing of the line may be shown if it contains a private key.
func understand(line string, member bool) (p parsed, cmd *command, err error) {
	p, err = parse(line)
	if ops.HasPrivateKey([]byte(line)) {
		return p, nil, misuse("命令里带着私钥。hop 没有保存它，但它可能留在了你电脑的命令历史里。私钥不要给任何人")
	}
	if len(p.args) == 0 {
		if err == nil && p.has("help") {
			return p, helpFor(""), nil
		}
		if err == nil {
			err = overview.repeats(p)
		}
		return p, overview, err
	}
	cmd, rest, findErr := findFor(member, p.args)
	switch {
	case findErr != nil:
		return p, nil, findErr
	case err != nil:
		return p, cmd, err
	case p.has("help"):
		return p, helpFor(cmd.name), nil
	}
	p.args = rest
	return p, cmd, cmd.accepts(p)
}

// fail reports an error and returns the exit code. With --json there is JSON on
// stdout; the message still goes to stderr, for whoever pipes stdout into jq.
func fail(ctx context.Context, r Request, p parsed, cmd *command, err error) int {
	f := explain(err)
	if f.code == codeInternal && ctx.Err() == nil {
		name := ""
		if cmd != nil {
			name = cmd.name
		}
		slog.Error("ssh hop command failed", "command", name, "person", r.Person, "err", err)
	}
	if p.has("json") {
		writeJSON(r.Stdout, map[string]any{"error": map[string]string{"code": f.code, "message": f.message}})
	}
	message := f.message + "\n"
	if f.hint != "" {
		message += f.hint + "\n"
	}
	if f.exit == ExitUsage {
		about := "ssh hop help"
		if cmd != nil && cmd.name != "" {
			about += " " + cmd.name
		}
		message += "查看用法：" + about + "\n"
	}
	io.WriteString(r.Stderr, message)
	return f.exit
}

func writeJSON(w io.Writer, v any) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if err := e.Encode(v); err != nil {
		panic(err) // the types in json.go can all be encoded
	}
	w.Write(b.Bytes())
}

// Codes of errors in JSON.
const (
	codeUsage      = "usage"
	codeNotFound   = "not_found"
	codeNotAllowed = "not_allowed"
	codeInternal   = "internal"
)

type failure struct {
	code    string // "" for what cannot happen to the commands that have --json
	exit    int
	message string
	hint    string // what to do about it, or ""
}

// explain puts an error into words and says what helps.
func explain(err error) failure {
	var (
		usage      *usageError
		notAllowed *notAllowedError
		input      *ops.InputError
		notFound   *ops.NotFoundError
		status     *ops.StatusError
		inUse      *ops.KeyInUseError
		mismatch   *mismatchError
		noGroup    *ops.NoGroupError
		notGranted *ops.NotGrantedError
		admin      *ops.AdminError
		member     *ops.MemberError
		exists     *ops.PersonExistsError
		alert      *ops.AlertError
		hostKeys   *hostKeyError
		probe      *ops.ProbeError
		noAddress  *ops.NoAddressError
	)
	message := ops.OneLine(err.Error()) // it may repeat what the user wrote
	switch {
	case errors.As(err, &usage):
		return failure{codeUsage, ExitUsage, message, ""}
	case errors.As(err, &notAllowed):
		return failure{codeNotAllowed, ExitFailed, message, ""}
	case errors.Is(err, ops.ErrNotAllowed):
		return failure{codeNotAllowed, ExitFailed, "你已经被移除，不能再使用 hop", "要继续使用，请联系管理员"}
	case errors.As(err, &hostKeys):
		return failure{"", ExitFailed, message, "在你自己的电脑上执行这条命令，取来主机公钥，再传给 hop：\n  " + hostKeys.command}
	case errors.As(err, &probe), errors.As(err, &noAddress):
		return failure{"", ExitFailed, message, ""}
	case errors.As(err, &input) && input.Field == ops.FieldKey:
		return failure{"", ExitFailed, message, "把公钥文件传进来：ssh hop person add 名字 < 公钥文件.pub"}
	case errors.As(err, &input) && input.Field == ops.FieldCode:
		return failure{"", ExitFailed, message + "，没有放行", "请对方重新念一遍机器屏幕上的核对码"}
	case errors.As(err, &input):
		return failure{codeUsage, ExitUsage, message, ""}
	case errors.As(err, &notFound) && notFound.Person != "":
		return failure{codeNotFound, ExitFailed, message, "查看所有人：ssh hop person ls"}
	case errors.As(err, &notFound) && notFound.Member:
		return failure{codeNotFound, ExitFailed, message, "查看你能登录的机器：ssh hop ls"}
	case errors.As(err, &notFound):
		return failure{codeNotFound, ExitFailed, message, "查看所有机器：ssh hop ls --all"}
	case errors.As(err, &status):
		return failure{"", ExitFailed, message, statusHint(status)}
	case errors.As(err, &mismatch):
		return failure{"", ExitFailed, message, "请对方重新看一遍机器屏幕。还是对不上，说明这不是要接入的机器，不要放行，拒绝它：ssh hop refuse " + mismatch.machine}
	case errors.As(err, &noGroup):
		return failure{"", ExitFailed, message, "机器的分组这样设：ssh hop set 机器 --group 组"}
	case errors.As(err, &notGranted) && notGranted.ViaGroup != "":
		return failure{"", ExitFailed, message, "要收回整个分组：ssh hop ungrant " + notGranted.Person.Name + " --group " + notGranted.ViaGroup}
	case errors.As(err, &admin) && admin.Drop:
		return failure{"", ExitFailed, message, "先改成成员：ssh hop person set " + admin.Person + " --member"}
	case errors.As(err, &member):
		return failure{"", ExitFailed, message, fmt.Sprintf("要开放：ssh hop grant %s --group 组\n要收回：ssh hop ungrant %s --group 组", member.Person, member.Person)}
	case errors.As(err, &exists):
		return failure{"", ExitFailed, message, fmt.Sprintf("只加公钥：ssh hop person add %s < 公钥文件.pub\n要开放：ssh hop grant %s --group 组", exists.Person, exists.Person)}
	case errors.Is(err, ops.ErrAlertsOff):
		return failure{"", ExitFailed, message, alertsOffHint}
	case errors.As(err, &alert):
		return failure{"", ExitFailed, message, alertErrorHint}
	case errors.As(err, &inUse), errors.As(err, &notGranted), errors.As(err, &admin), errors.Is(err, ops.ErrRemoveSelf), errors.Is(err, ops.ErrDemoteSelf):
		return failure{"", ExitFailed, message, ""}
	}
	return failure{codeInternal, ExitFailed, "hop 内部出错，操作可能没有完成。原因记在服务器上 hop 的日志里", ""}
}

// mismatchError is ops.ErrCodeMismatch with the name of the machine.
type mismatchError struct {
	machine string
	error
}

func statusHint(e *ops.StatusError) string {
	if e.Address != "" {
		return directHint(e)
	}
	const (
		invited = string(ops.StateInvited)
		pending = string(ops.StatePending)
		revoked = string(ops.StateRevoked)
	)
	invite := "ssh hop invite " + e.Machine
	switch {
	case e.Status == revoked:
		return "要重新接入，生成一条新的接入命令：" + invite
	case e.Status == invited && e.Action == ops.ActionAdd:
		return "不用那条命令了，就先作废它，再重新加入：ssh hop revoke " + e.Machine
	case e.Status == pending:
		return fmt.Sprintf("核对：ssh hop confirm %s 核对码\n不是要接入的机器就拒绝：ssh hop refuse %s", e.Machine, e.Machine)
	case e.Status == invited && e.Action == ops.ActionRefuse:
		return "要作废接入命令：ssh hop revoke " + e.Machine
	case e.Status == invited:
		return "请对方在机器上执行接入命令。命令找不到了就重新生成，旧的会作废：" + invite
	case e.Action == ops.ActionInvite:
		return "请换一个名字。要重新接入这一台，先吊销它：ssh hop revoke " + e.Machine
	case e.Action == ops.ActionAdd:
		return "请换一个名字。不再用那一台了，就先吊销它：ssh hop revoke " + e.Machine
	case e.Action == ops.ActionRefuse:
		return "要断开它，并永久作废它的密钥：ssh hop revoke " + e.Machine
	}
	return ""
}

func join(items []string) string { return strings.Join(items, "、") }
