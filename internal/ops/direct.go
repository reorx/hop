package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

const (
	// MaxHostKeyText is how much of the input for AddDirect is worth reading.
	MaxHostKeyText = 16 << 10

	sshPort = "22"
	maxHost = 253
)

// AddDirect adds a machine that hop connects to, at host or host:port, once it has
// found one there that has one of the host keys. These come from somebody who
// already trusts their connection to the machine: hostKeys is the content of its
// .pub files, or the lines about it in a known_hosts file. Whatever goes wrong,
// nothing is saved.
func (o *Ops) AddDirect(ctx context.Context, by int64, name, address string, hostKeys []byte, options InviteOptions) (ChangedMachine, error) {
	none := ChangedMachine{}
	if err := o.store.RequireAdmin(ctx, by); err != nil {
		return none, err
	}
	d, err := readDirect(name, address, options)
	if err != nil {
		return none, err
	}
	if d.HostKeys, err = readHostKeys(hostKeys); err != nil {
		return none, &InputError{FieldHostKey, err}
	}
	if err := o.nameIsFree(ctx, d.Name); err != nil {
		return none, err
	}
	keys := make([]string, len(d.HostKeys))
	for i, k := range d.HostKeys {
		keys[i] = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
	}
	if err := o.probe(ctx, d.Address, keys, false); err != nil {
		return none, err
	}
	row, changed, err := o.store.AddDirect(ctx, d, by, time.Now())
	if errors.Is(err, store.ErrNameTaken) { // since a moment ago
		if now := o.nameIsFree(ctx, d.Name); now != nil {
			err = now
		}
	}
	if err != nil {
		return none, err
	}
	o.lookAgain()
	o.connect(ctx, row.ID)
	out := ChangedMachine{Access: o.accessChange(changed)}
	if err := o.keyCommands(ctx, &out.Access, ToMachine(row.Name), machineIDs(changed.After), nil, nil); err != nil {
		return none, err
	}
	out.Machine, err = o.MachineByID(ctx, 0, row.ID)
	return out, err
}

// connect watches a machine and waits for the first check, so that nobody is told
// that it is still being checked. If ctx ends before that, the watching goes on.
func (o *Ops) connect(ctx context.Context, machineID int64) {
	o.live.Watch(machineID)
	o.live.Check(ctx, machineID)
}

// AddCommandFor is the command that adds a machine, or an InputError that AddDirect
// would return whatever the host keys are.
func AddCommandFor(name, address string, options InviteOptions) (string, error) {
	d, err := readDirect(name, address, options)
	if err != nil {
		return "", err
	}
	return AddCommand(d.Name, d.LoginUser, d.Address), nil
}

// readDirect reads everything but the host keys.
func readDirect(name, address string, options InviteOptions) (d store.Direct, err error) {
	d.LoginUser = defaultUser
	if d.Name, err = names.ParseHost(name); err != nil {
		return d, &InputError{FieldName, err}
	}
	if d.Address, err = parseAddress(address); err != nil {
		return d, err
	}
	settings, err := options.update(time.Now())
	if err != nil {
		return d, err
	}
	if options.User != nil {
		d.LoginUser = *options.User
		if err := checkUser(d.LoginUser); err != nil {
			return d, err
		}
	}
	if settings.Group != nil {
		d.Group = *settings.Group
	}
	if settings.Note != nil {
		d.Note = *settings.Note
	}
	if at := settings.ExpiresAt; at != nil && !at.IsZero() {
		d.ExpiresAt = at
	}
	return d, nil
}

// DirectMistakes finds all that is wrong with the input for AddDirect, by field,
// without connecting to anything. AddDirect itself stops at the first.
func DirectMistakes(name, address string, hostKeys []byte, options InviteOptions) map[string]error {
	out := options.Mistakes(name)
	if _, err := parseAddress(address); err != nil {
		out[FieldAddress] = err
	}
	if _, err := readHostKeys(hostKeys); err != nil {
		out[FieldHostKey] = err
	}
	return out
}

// nameIsFree is a StatusError if a machine has the name, or an invitation: somebody
// may be about to use that.
func (o *Ops) nameIsFree(ctx context.Context, name string) error {
	m, err := o.store.MachineByName(ctx, name)
	switch {
	case errors.Is(err, store.ErrNotFound), err == nil && m.Status == store.StatusRevoked:
		return nil
	case err != nil:
		return err
	}
	return statusError(ActionAdd, m)
}

var hostName = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_.-]*[a-z0-9])?$`)

// parseAddress turns what people type into host:port.
func parseAddress(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	bad := badInput(FieldAddress, "地址写成 cloud-3.example.com 或 192.0.2.31。端口不是 22 时写在后面，例如 192.0.2.31:2222")
	if s == "" {
		return "", badInput(FieldAddress, "没有写 hop 要连接的地址")
	}
	if strings.Contains(s, "/") { // or else a URL would seem to have a strange port
		return "", bad
	}
	if strings.Contains(s, "@") {
		return "", badInput(FieldAddress, "地址里不能有 @，登录用户要另外写")
	}
	if ip, err := netip.ParseAddr(s); err == nil && ip.Is6() {
		return "", badInput(FieldAddress, "IPv6 地址要放在方括号里，例如 [2001:db8::31] 或 [2001:db8::31]:2222")
	}
	host, port := s, sshPort
	if at := strings.LastIndexByte(s, ':'); at >= 0 && !strings.HasSuffix(s, "]") {
		host, port = s[:at], s[at+1:]
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return "", badInput(FieldAddress, "端口是 1 到 65535 之间的数字，例如 192.0.2.31:2222")
	} else {
		port = strconv.FormatUint(n, 10)
	}
	if inner, ok := strings.CutPrefix(host, "["); ok {
		ip, err := netip.ParseAddr(strings.TrimSuffix(inner, "]"))
		if err != nil || !ip.Is6() || ip.Zone() != "" || !strings.HasSuffix(inner, "]") {
			return "", bad
		}
		return net.JoinHostPort(ip.String(), port), nil
	}
	if len(host) > maxHost || !hostName.MatchString(host) {
		return "", bad
	}
	return net.JoinHostPort(host, port), nil
}

// ShortAddress is an address the way that people write it, without the usual port.
func ShortAddress(address string) string { return strings.TrimSuffix(address, ":"+sshPort) }

// readHostKeys reads .pub files and the lines of known_hosts files. ParseAuthorizedKey
// takes the host names of the latter for options. A line with a marker must not be
// skipped: whoever gives it may not know what it means.
func readHostKeys(text []byte) ([]ssh.PublicKey, error) {
	if HasPrivateKey(text) {
		return nil, ErrPrivateHostKey
	}
	if len(text) > MaxHostKeyText {
		return nil, ErrManyHostKeys
	}
	var keys []ssh.PublicKey
	n, old := 0, false
	for line := range bytes.Lines(text) {
		n++
		line = bytes.TrimSpace(line)
		switch {
		case len(line) == 0 || line[0] == '#':
			continue
		case line[0] == '@':
			return nil, ErrMarkedHostKey
		case slices.ContainsFunc(bytes.Fields(line), func(word []byte) bool { return string(word) == "ssh-dss" }):
			old = true
			continue
		}
		key, _, _, _, err := ssh.ParseAuthorizedKey(line)
		if err != nil {
			return nil, fmt.Errorf("第 %d 行不是主机公钥。一把公钥是一整行，以 ssh-ed25519、ecdsa-sha2 或 ssh-rsa 开头", n)
		}
		if _, ok := key.(*ssh.Certificate); ok {
			return nil, certificateError{}
		}
		if !slices.ContainsFunc(keys, func(k ssh.PublicKey) bool { return bytes.Equal(k.Marshal(), key.Marshal()) }) {
			keys = append(keys, key)
		}
	}
	switch {
	case len(keys) == 0 && old:
		return nil, errors.New("里面只有 DSA 公钥，hop 不支持。要 ssh-ed25519、ecdsa-sha2 或 ssh-rsa 开头的")
	case len(keys) == 0:
		return nil, ErrNoHostKeys
	case len(keys) > maxHostKeys:
		return nil, ErrManyHostKeys
	}
	return keys, nil
}

// probe connects to a machine before its address is saved. moving tells whether it
// is one that hop knows already.
func (o *Ops) probe(ctx context.Context, address string, hostKeys []string, moving bool) error {
	err := o.live.Probe(ctx, address, hostKeys)
	if err == nil || ctx.Err() != nil {
		return err
	}
	return &ProbeError{Address: address, Moving: moving, Err: err}
}

// ProbeError means that hop did not find the machine at an address, so nothing was
// saved. Err is one of the errors that hub.Probe returns.
type ProbeError struct {
	Address string
	Moving  bool // or else the machine is new
	Err     error
}

func (e *ProbeError) Unwrap() error { return e.Err }

// Field is which part of the input it is about, like that of an InputError.
func (e *ProbeError) Field() string {
	if errors.Is(e.Err, hub.ErrHostKey) || errors.Is(e.Err, hub.ErrNoHostKey) {
		return FieldHostKey
	}
	return FieldAddress
}

func (e *ProbeError) Error() string {
	at, nothing := ShortAddress(e.Address), "没有加入"
	if e.Moving {
		nothing = "地址没有改"
	}
	var refused *hub.RefusedError
	var unknown *net.DNSError
	var network net.Error
	switch {
	case errors.Is(e.Err, hub.ErrHostKey) && e.Moving:
		return at + " 的主机公钥和这台机器加入时的不一样，" + nothing + "。先确认地址没写错。重装过系统的机器公钥会变，要吊销后重新加入；没有重装过，就可能是有人在中间冒充它"
	case errors.Is(e.Err, hub.ErrHostKey):
		return at + " 的主机公钥和你给的不一样，" + nothing + "。先确认地址没写错、公钥是从这台机器取来的；都没错，就可能是有人在中间冒充它"
	case errors.Is(e.Err, hub.ErrNoHostKey):
		return at + " 上的 sshd 和 hop 没有共同支持的算法，没法比对主机公钥，" + nothing + "。它的版本可能太旧，升级 OpenSSH 之后再试"
	case errors.As(e.Err, &refused):
		return "hop 连上了 " + at + "，但对方没有按 SSH 回应，" + nothing + "。它说的是：“" + refused.Line + "”。检查端口是不是写错了；如果这是 sshd 拒绝连接的说明，过一会再试"
	case errors.Is(e.Err, hub.ErrNotListening):
		return at + " 拒绝了 hop 的连接，" + nothing + "。这个端口上没有程序在运行，或者防火墙拒绝了 hop。检查端口、sshd 和防火墙"
	case errors.Is(e.Err, hub.ErrSSHD):
		return "hop 连上了 " + at + "，但没有等到 SSH 的回应，" + nothing + "。检查端口是不是写错了，再看机器上的 sshd 是否正常"
	case errors.As(e.Err, &unknown) && unknown.IsNotFound:
		return "hop 查不到 " + unknown.Name + " 的地址，" + nothing + "。检查有没有写错；只在你那边的网络里才查得到的名字，请改用 IP 地址"
	case errors.As(e.Err, &network) && network.Timeout():
		return "hop 连不上 " + at + "，等了 10 秒没有回应，" + nothing + "。检查地址和端口，再看机器的防火墙有没有放行 hop"
	}
	return "hop 连不上 " + at + "，" + nothing + "。检查地址和端口，再看机器的防火墙有没有放行 hop"
}

// NoAddressError is a new address for a machine that connects to hop by itself.
type NoAddressError struct{ Machine string }

func (e *NoAddressError) Error() string {
	return e.Machine + " 是自己连到 hop 的，没有地址可以改"
}
