package ops

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func encodePEM(b *pem.Block) []byte { return pem.EncodeToMemory(b) }

// Made for this test and thrown away.
const shortRSAKey = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAAAgQCXvcYZEGOTXbxfNI9BHe8qfxHjdiMJyl7JWJNSGdVrU7Kv84b/DMTu/Jg0nHdv2+Rbt264P5J8Fstoyec2IQH+hmhLD5jIaw+jJjAFF5tKqYlYjtteZxTUOTRZmPkT0nIgN00T99n+qVgtlXXZ5UfC4kIJQ/36zux5TYL1yjL5pw== short"

const dsaKey = "ssh-dss AAAAB3NzaC1kc3MAAACBAP root@old"

func certificate() string {
	signer := must(ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))))
	c := &ssh.Certificate{Key: testKey(1), CertType: ssh.UserCert, ValidPrincipals: []string{"alice"}, ValidBefore: ssh.CertTimeInfinity}
	if err := c.SignCert(rand.Reader, signer); err != nil {
		panic(err)
	}
	return string(ssh.MarshalAuthorizedKey(c))
}

func TestHasPrivateKey(t *testing.T) {
	for text, want := range map[string]bool{
		"":                                    false,
		keyLine(1, "alice"):                   false,
		"备注：PRIVATE KEY 由 bob 保管":             false,
		"-----BEGIN OPENSSH PRIVATE KEY-----": true,
		"x -----BEGIN PRIVATE KEY----- y":     true,
		"-----BEGIN RSA PRIVATE KEY-----":     true,
		"PuTTY-User-Key-File-2: ssh-rsa":      true,
		strings.Repeat(" ", 5000) + "-----END EC PRIVATE KEY-----": true,
	} {
		if HasPrivateKey([]byte(text)) != want {
			t.Errorf("%.60q: want %v", text, want)
		}
	}
}
