// keyask talks to an sshd the way hop would, without any private key.
//
//	keyask hostkey <addr>               stop at the host key, like hop's check of a machine
//	keyask ask <addr> <user> <pub>...   which of these public keys would sshd accept?
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

var errStop = errors.New("stop here")

// recorder keeps the first bytes from the server: sshd may refuse a connection
// with a line of text in place of its version.
type recorder struct {
	net.Conn
	first bytes.Buffer
}

func (r *recorder) Read(p []byte) (int, error) {
	n, err := r.Conn.Read(p)
	if room := 200 - r.first.Len(); room > 0 {
		r.first.Write(p[:min(n, room)])
	}
	return n, err
}

// asker stands in for a key of which only the public half is known. Being asked
// to sign means that the server accepts the key.
type asker struct {
	pub      ssh.PublicKey
	accepted *string
}

func (a asker) PublicKey() ssh.PublicKey { return a.pub }
func (a asker) Sign(io.Reader, []byte) (*ssh.Signature, error) {
	return a.SignWithAlgorithm(nil, nil, "")
}
func (a asker) SignWithAlgorithm(io.Reader, []byte, string) (*ssh.Signature, error) {
	*a.accepted = ssh.FingerprintSHA256(a.pub)
	return nil, errStop
}

func handshake(addr string, cfg *ssh.ClientConfig) (firstLine string) {
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return err.Error()
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(8 * time.Second))
	r := &recorder{Conn: c}
	if conn, _, _, err := ssh.NewClientConn(r, addr, cfg); err == nil {
		conn.Close()
	}
	line, _, _ := strings.Cut(r.first.String(), "\n")
	return strings.TrimSpace(line)
}

type key struct {
	name string
	pub  ssh.PublicKey
}

func names(keys []key) string {
	var s []string
	for _, k := range keys {
		s = append(s, k.name)
	}
	return "[" + strings.Join(s, " ") + "]"
}

func main() {
	addr := os.Args[2]
	if os.Args[1] == "hostkey" {
		got := "no host key"
		line := handshake(addr, &ssh.ClientConfig{HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			got = "got the host key"
			return errStop
		}})
		fmt.Printf("%s, server's first line: %q\n", got, line)
		return
	}
	var left []key
	for _, f := range os.Args[4:] {
		raw, err := os.ReadFile(f)
		if err != nil {
			panic(err)
		}
		pub, comment, _, _, err := ssh.ParseAuthorizedKey(raw)
		if err != nil {
			panic(err)
		}
		left = append(left, key{comment, pub})
	}
	// A connection ends at the first accepted key, after refusing those before it.
	for n := 1; len(left) > 0; n++ {
		var accepted string
		var signers []ssh.Signer
		for _, k := range left {
			signers = append(signers, asker{k.pub, &accepted})
		}
		line := handshake(addr, &ssh.ClientConfig{User: os.Args[3], HostKeyCallback: ssh.InsecureIgnoreHostKey(),
			Auth: []ssh.AuthMethod{ssh.PublicKeys(signers...)}})
		if accepted == "" {
			fmt.Printf("connection %d: refused %s, server's first line: %q\n", n, names(left), line)
			return
		}
		for i, k := range left {
			if ssh.FingerprintSHA256(k.pub) == accepted {
				fmt.Printf("connection %d: refused %s, accepted %s\n", n, names(left[:i]), k.name)
				left = left[i+1:]
				break
			}
		}
	}
}
