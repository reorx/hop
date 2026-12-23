package ops

import (
	"context"
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

// EnrollRequest is what a machine sends with its invite code. Everything but Key
// is unverified text from a machine that nobody has checked yet.
type EnrollRequest struct {
	Code     string
	Key      ssh.PublicKey // the handshake proved that the machine holds it
	RemoteIP string
	Hostname string
	OS       string
	Arch     string
	HostKeys []string // authorized_keys format

	// Only from a machine that was not set up as a system service by root: who ran the
	// script, which is the only one who can log in, and how it starts, one of
	// store.Startup…. InsteadOf is root if the invitation says that and the person at
	// the machine agreed to log in as User instead.
	User, Startup, InsteadOf string
}

// checkOwnUser lets nobody but root be replaced: that is what invitations say by
// themselves, and everybody else was chosen by whoever made it.
func (r EnrollRequest) checkOwnUser() error {
	if r.User == "" && r.Startup == "" && r.InsteadOf == "" {
		return nil
	}
	if checkUser(r.User) != nil || checkStartup(r.Startup) != nil || r.InsteadOf != "" && r.InsteadOf != defaultUser {
		return ErrOwnUser
	}
	return nil
}

func checkStartup(startup string) error {
	switch startup {
	case store.StartupService, store.StartupCron, store.StartupManual:
		return nil
	}
	return ErrStartup
}

type EnrollResult struct {
	Name      string
	User      string
	CheckCode string
	LoginKeys []string // authorized_keys lines, with the comment hop:name
}

const (
	maxHostKeys = 16
	maxReported = 100 // characters of the host name and the like
)

// Enroll registers a machine. It returns ErrInvalidCode if the code does not
// work, ErrHostKeys, ErrOwnUser, a KeyInUseError, or a store.OtherUserError if the
// invitation is for another login user. Only success uses up the code, and the same
// key may present it again to get the same answer.
func (o *Ops) Enroll(ctx context.Context, r EnrollRequest) (EnrollResult, error) {
	hash, err := names.HashInviteCode(r.Code)
	if err != nil {
		return EnrollResult{}, ErrInvalidCode
	}
	hostKeys, err := parseHostKeys(r.HostKeys)
	if err != nil {
		return EnrollResult{}, err
	}
	if err := r.checkOwnUser(); err != nil {
		return EnrollResult{}, err
	}
	m, err := o.store.Enroll(ctx, store.Enrollment{
		CodeHash: hash, Key: r.Key, HostKeys: hostKeys, IP: r.RemoteIP,
		Hostname: reported(r.Hostname), OS: reported(r.OS), Arch: reported(r.Arch),
		User: r.User, Startup: r.Startup, InsteadOf: r.InsteadOf,
	}, time.Now())
	if err != nil {
		return EnrollResult{}, inWords(err)
	}
	result, err := o.enrollResult(ctx, m)
	result.CheckCode = names.CheckCode(r.Key)
	return result, err
}

// LoginKeys tells a machine which keys should be installed on it now. key is the
// machine's own, proven by the handshake. It is ErrInvalidCode unless the machine
// waits for confirmation or may dial in. startup is how the machine says it starts
// now, one of store.Startup…, or empty if it does not say; anything else is
// ErrStartup. It is ignored if root has installed a system service there.
func (o *Ops) LoginKeys(ctx context.Context, key ssh.PublicKey, startup string) (EnrollResult, error) {
	if startup != "" {
		if err := checkStartup(startup); err != nil {
			return EnrollResult{}, err
		}
	}
	m, err := o.store.MachineByFingerprint(ctx, ssh.FingerprintSHA256(key))
	if errors.Is(err, store.ErrNotFound) {
		return EnrollResult{}, ErrInvalidCode
	}
	if err != nil {
		return EnrollResult{}, err
	}
	if m.Status != store.StatusPending && !m.CanConnect(time.Now()) {
		return EnrollResult{}, ErrInvalidCode
	}
	if startup != "" && startup != m.Startup {
		if err := o.store.SetStartup(ctx, m.ID, startup); err != nil {
			return EnrollResult{}, err
		}
	}
	return o.enrollResult(ctx, m)
}

// enrollResult has the keys of those who may log in to the machine and of nobody else.
func (o *Ops) enrollResult(ctx context.Context, m store.Machine) (EnrollResult, error) {
	keys, err := o.keysFor(ctx, m.ID)
	return EnrollResult{Name: m.Name, User: m.LoginUser, LoginKeys: keys}, err
}

// reported is what a machine says about itself, safe to show.
func reported(s string) string { return Shorten(strings.TrimSpace(OneLine(s)), maxReported) }

// parseHostKeys skips DSA keys, which old systems have next to better ones.
func parseHostKeys(lines []string) ([]ssh.PublicKey, error) {
	if len(lines) > maxHostKeys {
		return nil, ErrHostKeys
	}
	var keys []ssh.PublicKey
	for _, line := range lines {
		if isDSA([]byte(line)) {
			continue
		}
		key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(line))
		if err != nil || len(options) > 0 || len(rest) > 0 {
			return nil, ErrHostKeys
		}
		if _, ok := key.(*ssh.Certificate); ok {
			return nil, ErrHostKeys
		}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil, ErrHostKeys
	}
	return keys, nil
}
