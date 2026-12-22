package httpd

import (
	"context"
	"crypto/ecdsa"
	"crypto/rsa"
	"fmt"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
	"github.com/reorx/hop/internal/text"
)

// crew is the page of all people.
type crew struct {
	State   string // changes with who is there and what is asked
	People  []member
	Result  *result // of what has just been done
	Problem string
}

// result tells what has been done, and what is left to do. A page that shows one
// is the answer to the form itself: hop does not keep it.
type result struct {
	Title   string
	Say     []string
	Address string // of these pages, to send to Person, who is new
	Person  string
	Keys    keysLeft
}

// keysLeft is what is left to do about public keys on the machines, which hop
// cannot change by itself.
type keysLeft struct {
	Install, Need string // the command, and why
	Later         string // what needs no command
	Remove, Of    string // the command, and whose keys are still there
	On            string // the machines
	Unreachable   string // machines that they will not reach now
}

func keysAfter(c ops.AccessChange, gained, lost []string) keysLeft {
	return keysLeft{Install: c.Install, Need: "机器上有了 " + strings.Join(gained, "、") + " 的公钥才能登录。",
		Remove: c.Remove, Of: strings.Join(lost, "、"), On: "机器", Unreachable: strings.Join(c.Unreachable, "、")}
}

func dropped(c ops.AccessChange) string {
	if len(c.Dropped) == 0 {
		return ""
	}
	return fmt.Sprintf("%d 个正在进行的登录已经断开。", len(c.Dropped))
}

type member struct {
	ID        int64
	Name      string
	Role      string
	Me        bool
	Since     string
	All       bool // may log in to all machines
	Reach     []reach
	Keys      []memberKey
	Access    string // the address of the form for what they may do
	KeyFor    string // the address of the form for another key
	AskRemove string // the address of the question whether to remove them
	Asking    bool
	Error     string
}

type memberKey struct{ Comment, Type, Short, Fingerprint, Used string }

// shortened is enough of a fingerprint to tell the keys of a person apart.
func shortened(fingerprint string) string {
	hash := strings.TrimPrefix(fingerprint, "SHA256:")
	if len(hash) < 12 {
		return fingerprint
	}
	return "SHA256:" + hash[:4] + "…" + hash[len(hash)-4:]
}

func (s *site) people(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	s.showPeople(w, r, who, http.StatusOK, func(*crew) {})
}

// showPeople lets change put what went wrong on the page.
func (s *site) showPeople(w http.ResponseWriter, r *http.Request, who ops.WebSession, code int, change func(*crew)) {
	c, err := s.crew(r.Context(), who, r.FormValue("remove"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	here := "/people"
	for _, m := range c.People {
		if m.Asking {
			here = m.AskRemove
		}
	}
	change(c)
	s.show(w, r, code, "people", frame{Title: "人员", Address: here, Who: who, Section: "people"}, c)
}

func (s *site) showResult(w http.ResponseWriter, r *http.Request, who ops.WebSession, done *result) {
	s.showPeople(w, r, who, http.StatusOK, func(c *crew) { c.Result = done })
}

func (s *site) crew(ctx context.Context, who ops.WebSession, asking string) (*crew, error) {
	now := time.Now()
	people, err := s.Ops.People(ctx, who.PersonID)
	if err != nil {
		return nil, err
	}
	machines, err := s.Ops.Machines(ctx, who.PersonID, false)
	if err != nil {
		return nil, err
	}
	c := &crew{}
	inUse := s.Ops.KeysInUse()
	for _, p := range people {
		m := member{ID: p.ID, Name: p.Name, Role: text.Role(p.Role), Me: p.ID == who.PersonID, Since: p.CreatedAt.In(time.Local).Format(time.DateOnly),
			All: p.Role == store.RoleAdmin, Reach: reachOf(p, machines),
			Access: accessOf(p.Name), KeyFor: address("/people/new", "key_for", p.Name), AskRemove: address("/people", "remove", p.Name)}
		m.Asking = p.Name == asking && !m.Me
		for _, k := range p.Keys {
			used := "还没用过"
			switch {
			case inUse[k.Fingerprint]:
				used = "正在使用"
			case k.LastUsedAt != nil:
				used = text.When(*k.LastUsedAt, now) + " 用过"
			}
			m.Keys = append(m.Keys, memberKey{Comment: k.Comment, Type: keyType(k), Short: shortened(k.Fingerprint), Fingerprint: k.Fingerprint, Used: used})
		}
		c.People = append(c.People, m)
		c.State += fmt.Sprintf("%d:%d ", p.ID, len(p.Keys))
	}
	return c, nil
}

// keyType is the kind of a key as people know it, such as ED25519 or RSA 4096.
func keyType(k store.PersonKey) string {
	name, _, _ := strings.Cut(k.PublicKey, " ")
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(k.PublicKey))
	if err != nil {
		return name
	}
	hardware := ""
	if strings.HasPrefix(name, "sk-") {
		hardware = "，在硬件密钥上"
	}
	if c, ok := key.(ssh.CryptoPublicKey); ok {
		switch c := c.CryptoPublicKey().(type) {
		case *rsa.PublicKey:
			return fmt.Sprintf("RSA %d", c.N.BitLen())
		case *ecdsa.PublicKey:
			return fmt.Sprintf("ECDSA %d", c.Curve.Params().BitSize) + hardware
		}
	}
	if strings.Contains(name, "ed25519") {
		return "ED25519" + hardware
	}
	return name
}

// personForm is for a new person, or for another key of the person KeyFor.
type personForm struct {
	Name, Key string
	KeyFor    string
	Me        bool
	Errors    map[string]string

	// Only for a new person.
	ticks  ticks
	Picker picker
	Sum    sum
}

func (s *site) newPerson(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	form := personForm{KeyFor: r.URL.Query().Get("key_for")}
	if form.KeyFor != "" {
		known, err := s.known(r.Context(), who, form.KeyFor)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if !known {
			s.noPerson(w, r, who, form.KeyFor)
			return
		}
	}
	s.showPersonForm(w, r, who, http.StatusOK, form)
}

func (s *site) known(ctx context.Context, by ops.WebSession, person string) (bool, error) {
	people, err := s.Ops.People(ctx, by.PersonID)
	for _, p := range people {
		if p.Name == person {
			return true, nil
		}
	}
	return false, err
}

func (s *site) noPerson(w http.ResponseWriter, r *http.Request, who ops.WebSession, name string) {
	message := "没有这个人"
	if names.CheckPerson(name) == nil {
		message = (&ops.NotFoundError{Person: name}).Error()
	}
	s.showPeople(w, r, who, http.StatusNotFound, func(c *crew) { c.Problem = message + "，可能刚刚被移除了。" })
}

func (s *site) showPersonForm(w http.ResponseWriter, r *http.Request, who ops.WebSession, code int, form personForm) {
	form.Me = form.KeyFor == who.Person
	title, path := "加人", "/people/new"
	if form.KeyFor != "" {
		title, path = "加公钥", address("/people/new", "key_for", form.KeyFor)
	} else if err := s.fillIn(r.Context(), who, &form); err != nil {
		s.fail(w, r, err)
		return
	}
	s.show(w, r, code, "person", frame{Title: title, Address: path, Who: who, Section: "people"}, form)
}

// fillIn adds the machines to choose from and what is chosen.
func (s *site) fillIn(ctx context.Context, who ops.WebSession, form *personForm) error {
	machines, err := s.Ops.Machines(ctx, who.PersonID, false)
	if err != nil {
		return err
	}
	form.Picker = newPicker(machines, ticks{}, form.ticks)
	form.Sum, err = s.sumOfNew(ctx, who.PersonID, form.Name, form.ticks.forNew())
	if err != nil && understood(err) { // the form says so already
		form.Sum, err = sum{Problem: why(err)}, nil
	}
	return err
}
