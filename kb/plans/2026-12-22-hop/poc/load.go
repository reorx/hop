package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"log"
	"time"

	"golang.org/x/crypto/ssh"
)

// runLoad opens n idle machine connections, each with its own key, and holds them.
func runLoad(addr string, n int) {
	for i := 0; i < n; i++ {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			log.Fatal(err)
		}
		c, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
			User:            roleMachine,
			Auth:            []ssh.AuthMethod{ssh.PublicKeys(must(ssh.NewSignerFromKey(priv)))},
			HostKeyCallback: ssh.InsecureIgnoreHostKey(), // loopback load test only
		})
		if err != nil {
			log.Fatal(err)
		}
		ok, _, err := c.SendRequest("tcpip-forward", true, ssh.Marshal(forward{"localhost", 22}))
		if err != nil || !ok {
			log.Fatalf("publish refused: %v", err)
		}
	}
	log.Printf("%d machines connected", n)
	time.Sleep(time.Hour)
}
