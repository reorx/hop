package ops

import (
	"fmt"
	"net"
	"regexp"
	"strings"
)

// ScriptCommand is what to run on a machine to use the install script: arg is an
// invite code, --check or --uninstall.
func (o *Ops) ScriptCommand(arg string) string {
	return "curl -fsSL " + o.publicURL + "/install.sh | bash -s -- " + arg
}

// StartCommand is what to run on a machine that is StartedByHand. The install script
// has put the program there.
const StartCommand = "~/.config/hop/dial"

// HostKeysCommand is what people run on their own computer to get the public host
// keys of a machine, over a connection that they trust already. address is host or
// host:port.
func HostKeysCommand(user, address string) string {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		host, port = strings.Trim(address, "[]"), sshPort
	}
	to := user + "@" + host
	if port != sshPort {
		to = "-p " + port + " " + to
	}
	return "ssh " + to + " 'cat /etc/ssh/ssh_host_*_key.pub'"
}

// AddCommand adds a machine that hop connects to.
func AddCommand(name, user, address string) string {
	command := HostKeysCommand(user, address) + " | ssh hop add " + name + " " + ShortAddress(address)
	if user != defaultUser {
		command += " --user " + user
	}
	return command
}

// InstallKeysCommand is what people run on their own computer to install public
// keys on machines. of is what follows ssh hop keys and says whose: the name of a
// person or ToMachine. It can be repeated. The keys are fetched before the
// loop: in a pipe, a failure to fetch them would look like success. Like sync_keys
// in install.sh, it compares the key and not the line, which an administrator may
// have restricted with options in front.
func InstallKeysCommand(of string, machines []Machine) string {
	return fmt.Sprintf(`pub=$(ssh hop keys %s) && for m in %s; do
  echo "$pub" | ssh $m 'while read -r t k n; do grep -qs "^[[:blank:]]*[^#[:blank:]].*$k" ~/.ssh/authorized_keys || printf "\n%%s\n" "$t $k $n" >> ~/.ssh/authorized_keys; done' && echo "$m 已装好" || echo "$m 没装上"
done`, of, targets(machines))
}

// RemoveKeysCommand is what people run on their own computer to take the keys of
// people off machines. The names are patterns of sed, which would otherwise take
// the dots in them for any character.
func RemoveKeysCommand(people []string, machines []Machine) string {
	lines := make([]string, len(people))
	for i, p := range people {
		lines[i] = "/ " + keyComment + regexp.QuoteMeta(p) + `\$/d`
	}
	return fmt.Sprintf(`for m in %s; do
  ssh -n $m 'sed -i.hop "%s" ~/.ssh/authorized_keys && rm ~/.ssh/authorized_keys.hop' && echo "$m 已删除" || echo "$m 没删掉"
done`, targets(machines), strings.Join(lines, ";"))
}

func targets(machines []Machine) string {
	out := make([]string, len(machines))
	for i, m := range machines {
		out[i] = m.Target()
	}
	return strings.Join(out, " ")
}
