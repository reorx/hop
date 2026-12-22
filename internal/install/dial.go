// Package install holds what is installed on a machine.
package install

import "strconv"

// Dial is the ssh with which a machine stays connected to hop. The service that
// the install script writes and the machines of the end-to-end tests both run
// this command, so what is tested is what is in use.
//
// The fields become words of a command line. The install script may put a
// reference to a shell variable in one, if the value never has a space.
type Dial struct {
	KeyFile    string
	KnownHosts string // file with hop's host key
	Host       string
	Port       int
	SSHD       string // where the machine's own sshd listens, such as 127.0.0.1:22
}

// Command is the command, word by word. It starts ssh through env, because
// SELinux does not let systemd start ssh itself.
func (d Dial) Command() []string {
	return []string{
		"/usr/bin/env", "ssh", "-N", "-T", "-F", "/dev/null", "-i", d.KeyFile, "-p", strconv.Itoa(d.Port),
		"-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile=" + d.KnownHosts, "-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "ExitOnForwardFailure=yes", "-o", "ConnectTimeout=15",
		"-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3",
		"-R", "22:" + d.SSHD, "machine@" + d.Host,
	}
}
