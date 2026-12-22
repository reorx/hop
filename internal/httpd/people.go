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
	State  string // changes with who is there and what is asked
	People []member
	Added  *added
	// Removed is somebody who has just been removed, and Remove the command that
	// takes the keys off the machines.
	Removed, Remove string
	Problem         string
	Enrolled        int    // machines that keys can be installed on
	Install         string // the command that installs everybody's keys
	Unreachable     string // machines that it will not reach now
}

type added struct {
	Name    string
	New     bool // and not one more key for somebody
	Address string
}

type member struct {
	ID        int64
	Name      string
	Me        bool
	Since     string
	Keys      []memberKey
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
	q, here := r.URL.Query(), "/people"
	for _, m := range c.People {
		if m.Name == q.Get("added") {
			c.Added = &added{Name: m.Name, New: q.Get("new") != "", Address: s.origin}
		}
		if m.Name == q.Get("removed") { // they are back
			q.Del("removed")
		}
		if m.Asking {
			here = m.AskRemove
		}
	}
	if name := q.Get("removed"); names.CheckPerson(name) == nil {
		machines, err := s.Ops.Enrolled(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		c.Removed = name
		if len(machines) > 0 {
			c.Remove = ops.RemoveKeysCommand(name, machines)
		}
	}
	change(c)
	s.show(w, r, code, "people", frame{Title: "人员", Address: here, Person: who.Person, Section: "people"}, c)
}

func (s *site) crew(ctx context.Context, who ops.WebSession, asking string) (*crew, error) {
	now := time.Now()
	people, err := s.Ops.People(ctx)
	if err != nil {
		return nil, err
	}
	machines, err := s.Ops.Enrolled(ctx)
	if err != nil {
		return nil, err
	}
	c := &crew{Enrolled: len(machines)}
	if len(machines) > 0 {
		c.Install = ops.InstallKeysCommand(machines)
		c.Unreachable = unreachable(machines)
	}
	inUse := s.Ops.KeysInUse()
	for _, p := range people {
		m := member{ID: p.ID, Name: p.Name, Me: p.ID == who.PersonID, Since: p.CreatedAt.In(time.Local).Format(time.DateOnly),
			KeyFor: address("/people/new", "key_for", p.Name), AskRemove: address("/people", "remove", p.Name)}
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

func unreachable(machines []ops.Machine) string {
	var out []string
	for _, m := range machines {
		if m.State != ops.StateOnline {
			out = append(out, m.Name)
		}
	}
	return strings.Join(out, "、")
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
}

func (s *site) newPerson(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	form := personForm{KeyFor: r.URL.Query().Get("key_for")}
	if form.KeyFor != "" {
		known, err := s.known(r.Context(), form.KeyFor)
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

func (s *site) known(ctx context.Context, person string) (bool, error) {
	people, err := s.Ops.People(ctx)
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
	}
	s.show(w, r, code, "person", frame{Title: title, Address: path, Person: who.Person, Section: "people"}, form)
}
