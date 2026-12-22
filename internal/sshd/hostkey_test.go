package sshd

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
)

func text(s ssh.Signer) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey())))
}

func signer(key crypto.Signer, err error) ssh.Signer {
	return must(ssh.NewSignerFromKey(must(key, err)))
}

// readFrom runs ReadHostKey against a server that has the given host keys.
func readFrom(t *testing.T, config ssh.Config, registered []string, keys ...ssh.Signer) (hub.HostKey, error) {
	t.Helper()
	server := &ssh.ServerConfig{Config: config, NoClientAuth: true}
	for _, k := range keys {
		server.AddHostKey(k)
	}
	ours, theirs := newMemConn("127.0.0.1")
	go ssh.NewServerConn(theirs, server)
	defer ours.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return ReadHostKey(ctx, ours, registered)
}

func TestReadHostKey(t *testing.T) {
	ed := newSigner()
	rsaKey := signer(rsa.GenerateKey(rand.Reader, 2048))
	ec := signer(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	otherRSA := signer(rsa.GenerateKey(rand.Reader, 2048))
	for _, c := range []struct {
		name       string
		registered []ssh.Signer
		has        []ssh.Signer
		wantKey    ssh.Signer
		wantOK     bool
	}{
		{"all of them", []ssh.Signer{rsaKey, ec, ed}, []ssh.Signer{ed, ec, rsaKey}, nil, true},
		{"only the RSA key was registered", []ssh.Signer{rsaKey}, []ssh.Signer{ed, ec, rsaKey}, rsaKey, true},
		{"only the ECDSA key was registered", []ssh.Signer{ec}, []ssh.Signer{ed, ec, rsaKey}, ec, true},
		{"new key of the same type", []ssh.Signer{rsaKey}, []ssh.Signer{ed, otherRSA}, otherRSA, false},
		{"the registered type is gone", []ssh.Signer{rsaKey}, []ssh.Signer{ed}, ed, false},
	} {
		var registered []string
		for _, k := range c.registered {
			registered = append(registered, text(k))
		}
		got, err := readFrom(t, ssh.Config{}, registered, c.has...)
		if err != nil || got.Registered != c.wantOK || c.wantKey != nil && got.Fingerprint != ssh.FingerprintSHA256(c.wantKey.PublicKey()) {
			t.Errorf("%s: %+v, %v", c.name, got, err)
		}
	}
}

// Old systems only have algorithms that nobody should log in with any more. The
// check sends no secrets, and must not report them as silent.
func TestReadHostKeyFromAnOldServer(t *testing.T) {
	old := ssh.InsecureAlgorithms()
	rsaKey := must(ssh.NewSignerWithAlgorithms(signer(rsa.GenerateKey(rand.Reader, 2048)).(ssh.AlgorithmSigner), []string{ssh.KeyAlgoRSA}))
	for _, kex := range old.KeyExchanges {
		if strings.HasPrefix(kex, "diffie-hellman-group-exchange") {
			continue // x/crypto only implements the client side
		}
		got, err := readFrom(t, ssh.Config{KeyExchanges: []string{kex}, Ciphers: old.Ciphers, MACs: old.MACs}, []string{text(rsaKey)}, rsaKey)
		if err != nil || !got.Registered {
			t.Errorf("%s: %+v, %v", kex, got, err)
		}
	}
}

func TestReadHostKeyGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ours, theirs := newMemConn("127.0.0.1")
		defer ours.Close()
		theirs.Write([]byte("SSH-2.0-hangs\r\n"))
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := ReadHostKey(ctx, ours, nil); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("a hanging server: %v", err)
		}
	})
	ours, theirs := newMemConn("127.0.0.1")
	theirs.Write([]byte("SSH-2.0-dies\r\n"))
	theirs.Close()
	if _, err := ReadHostKey(context.Background(), ours, nil); err == nil {
		t.Fatal("a server that hangs up was fine")
	}
}

func TestHostKeyAlgorithms(t *testing.T) {
	ed, rsaKey := newSigner(), signer(rsa.GenerateKey(rand.Reader, 2048))
	got := hostKeyAlgorithms([]string{text(rsaKey), text(ed), "unknown-type AAAA"})
	if want := []string{ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSA, ssh.KeyAlgoED25519}; !slices.Equal(got[:4], want) {
		t.Errorf("registered types first: %v", got)
	}
	seen := map[string]bool{}
	for _, a := range got {
		if seen[a] || strings.Contains(a, "cert") || a == "unknown-type" {
			t.Errorf("%s is repeated or useless: %v", a, got)
		}
		seen[a] = true
	}
	if !seen[ssh.KeyAlgoECDSA256] {
		t.Errorf("the other types are missing: %v", got)
	}
}
