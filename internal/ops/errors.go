package ops

import (
	"errors"
	"fmt"
	"strings"

	"github.com/reorx/hop/internal/store"
)

// The messages of these errors are for people to read. They say what is wrong
// but not which command or button helps, which is up to the caller.
var (
	// ErrInvalidCode is any invite code that does not work, for whatever reason.
	ErrInvalidCode = store.ErrInvalidCode
	// ErrNotAllowed is a member doing what only administrators may do, or somebody
	// who has been removed doing anything.
	ErrNotAllowed = store.ErrNotAllowed
	// ErrHostKeys is a machine reporting host keys that cannot be used.
	ErrHostKeys = errors.New("the machine must report between 1 and 16 host keys, one per line, without options")

	ErrCodeMismatch = errors.New("核对码对不上，没有放行")
	ErrRemoveSelf   = errors.New("不能移除自己")
	ErrDemoteSelf   = errors.New("不能把自己改成成员")
)

// Fields of an InputError.
const (
	FieldName  = "name" // of a machine or a person
	FieldGroup = "group"
	FieldUntil = "until"
	FieldNote  = "note"
	FieldUser  = "user"
	FieldCode  = "code" // the check code
	FieldKey   = "key"  // a person's public key
	FieldRole  = "role"
)

// InputError is a value that cannot be right whatever hop knows about machines
// and people.
type InputError struct {
	Field string
	Err   error
}

func (e *InputError) Error() string { return e.Err.Error() }
func (e *InputError) Unwrap() error { return e.Err }

// What can be wrong with FieldKey, besides store.ErrCertificate. None of the
// messages repeats the input: it may be a private key.
var (
	ErrPrivateKey  = errors.New("收到的是私钥，不是公钥。hop 没有保存它。私钥不要给任何人，这里要的是文件名以 .pub 结尾的那个文件")
	ErrNoKey       = errors.New("没有收到公钥")
	ErrNotAKey     = errors.New("这不是一把完整的公钥。公钥是一整行，以 ssh-ed25519 或 ssh-rsa 之类的类型开头")
	ErrSeveralKeys = errors.New("收到了不止一行内容，一次只能加一把公钥")
	ErrKeyOptions  = errors.New("公钥前面带着限制条件，hop 不支持。只留下从类型（例如 ssh-ed25519）开始的部分")
	ErrWeakKey     = errors.New("这把公钥太弱，不安全。请换用 ed25519，或者 2048 位以上的 RSA")
)

// certificateError is store.ErrCertificate in words for people.
type certificateError struct{}

func (certificateError) Error() string { return "这是 SSH 证书，hop 只收普通的公钥" }
func (certificateError) Unwrap() error { return store.ErrCertificate }

// NotFoundError is a name that nobody has. Either Machine or Person is set.
type NotFoundError struct {
	Machine string
	Person  string
	Member  bool // a member asked, who does not get to know whether the machine exists
}

func (e *NotFoundError) Unwrap() error { return store.ErrNotFound }

func (e *NotFoundError) Error() string {
	if e.Person != "" {
		return "没有叫 " + e.Person + " 的人"
	}
	if e.Member {
		return "没有叫 " + e.Machine + " 的机器，或者没有开放给你"
	}
	return "没有叫 " + e.Machine + " 的机器"
}

// NoGroupError is a group in which there is no machine.
type NoGroupError struct {
	Group  string
	Groups []string // that there are
}

func (e *NoGroupError) Error() string {
	if len(e.Groups) == 0 {
		return "没有叫 " + e.Group + " 的分组，现在还没有机器设了分组"
	}
	return "没有叫 " + e.Group + " 的分组。现有的分组：" + strings.Join(e.Groups, "、")
}

// NotGrantedError is taking away what was not granted. Without a group and a
// machine, that is because nothing was. Person is as they are now.
type NotGrantedError struct {
	Person   store.Person
	Group    string
	Machine  string
	ViaGroup string // why they may log in to Machine all the same, or ""
}

func (e *NotGrantedError) Error() string {
	name := e.Person.Name
	var now []string
	for _, g := range e.Person.Groups {
		now = append(now, "分组 "+g)
	}
	now = append(now, e.Person.Machines...)
	state := "现在什么都没有开放给 " + name
	if len(now) > 0 {
		state = "现在开放给 " + name + " 的有：" + strings.Join(now, "、")
	}
	switch {
	case e.ViaGroup != "":
		return e.Machine + " 没有单独开放给 " + name + "，什么都没改。" + name + " 能登录它，是因为开放了分组 " + e.ViaGroup
	case e.Machine != "":
		return e.Machine + " 没有开放给 " + name + "，什么都没改。" + state
	case e.Group != "":
		return "分组 " + e.Group + " 没有开放给 " + name + "，什么都没改。" + state
	}
	return state + "，没有要收回的"
}

// AdminError is granting something to an administrator or taking it away. Person
// is empty if they are only becoming one.
type AdminError struct {
	Person string
	Drop   bool
}

func (e *AdminError) Error() string {
	if e.Drop {
		return e.Person + " 是管理员，能登录所有机器，不能只收回一部分"
	}
	return e.Person + " 是管理员，本来就能登录所有机器，不用开放"
}

// MemberError is making somebody a member who is one, together with a change of
// what is granted to them: it is not clear whether that should replace the rest.
type MemberError struct{ Person string }

func (e *MemberError) Error() string { return e.Person + " 本来就是成员，什么都没改" }

// PersonExistsError is adding somebody with a role or grants who is there already.
type PersonExistsError struct{ Person string }

func (e *PersonExistsError) Error() string {
	return "已经有叫 " + e.Person + " 的人，没有加公钥，也没有改权限"
}

// KeyInUseError is a public key that is already registered.
type KeyInUseError struct{ *store.KeyInUseError }

func (e *KeyInUseError) Unwrap() error { return e.KeyInUseError }

func (e *KeyInUseError) Error() string {
	if e.Person != "" {
		return "这把公钥已经登记在 " + e.Person + " 名下"
	}
	return "这把公钥已经登记为机器 " + e.Machine + " 的密钥，不能再有别的用途"
}

// Actions of a StatusError.
const (
	ActionInvite  = "invite"
	ActionConfirm = "confirm"
	ActionRefuse  = "refuse"
	ActionUpdate  = "update"
	ActionKick    = "kick"
	ActionCheck   = "check"
	ActionRevoke  = "revoke"
	ActionKeys    = "keys" // asking for the keys of those who may log in
)

// StatusError is an action that does not fit the status of the machine, which is
// one of store.Status….
type StatusError struct {
	Action  string
	Machine string
	Status  string
}

func (e *StatusError) Unwrap() error { return store.ErrWrongStatus }

func (e *StatusError) Error() string {
	switch {
	case e.Status == store.StatusRevoked:
		return e.Machine + " 已经吊销了"
	case e.Status == store.StatusPending && e.Action == ActionInvite:
		return e.Machine + " 已经执行过接入命令，正在等你确认"
	case e.Status == store.StatusPending:
		return e.Machine + " 还在等你确认，没有连上来"
	case e.Status == store.StatusInvited:
		return e.Machine + " 还没有执行接入命令"
	case e.Action == ActionInvite:
		return "已经有一台叫 " + e.Machine + " 的机器"
	case e.Action == ActionRefuse:
		return e.Machine + " 已经放行，不能再拒绝"
	}
	return e.Machine + " 已经放行，不用再确认"
}

// inWords turns what the store says about keys into errors for people.
func inWords(err error) error {
	var used *store.KeyInUseError
	switch {
	case errors.As(err, &used):
		return &KeyInUseError{used}
	case errors.Is(err, store.ErrCertificate):
		return &InputError{FieldKey, certificateError{}}
	}
	return err
}

func badInput(field, format string, args ...any) error {
	return &InputError{field, fmt.Errorf(format, args...)}
}
