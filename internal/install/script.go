package install

import (
	"bytes"
	_ "embed"
	"errors"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"text/template"

	"golang.org/x/crypto/ssh"
)

//go:embed install.sh
var source string

var script = template.Must(template.New("install.sh").Funcs(template.FuncMap{"quote": quote}).Parse(source))

// Address is where machines and people reach hop by SSH.
type Address struct {
	Host string
	Port int
}

var ErrAddress = errors.New("地址要写成 主机:端口，例如 hop.example.com:17300，主机是机器和人都能连到的域名或 IP")

// hostName is stricter than DNS so that a host needs no quoting anywhere, be it
// in a shell, in a systemd unit or in known_hosts.
var hostName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// ParseAddress reads host:port, or [host]:port for IPv6.
func ParseAddress(s string) (Address, error) {
	host, portText, err := net.SplitHostPort(s)
	if err != nil {
		return Address{}, ErrAddress
	}
	host = strings.ToLower(host)
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return Address{}, ErrAddress
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.IsUnspecified() || ip.Zone() != "" {
			return Address{}, ErrAddress
		}
	} else if !hostName.MatchString(host) {
		return Address{}, ErrAddress
	}
	return Address{host, int(port)}, nil
}

// knownHost is a line of known_hosts.
func (a Address) knownHost(key ssh.PublicKey) string {
	name := a.Host
	if a.Port != 22 {
		name = "[" + a.Host + "]:" + strconv.Itoa(a.Port)
	}
	return name + " " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

type Config struct {
	Address Address
	HostKey ssh.PublicKey // hop's
	URL     string        // where /install.sh is, without a slash at the end
}

// Script is what machines run to enroll, and later to repair, check or remove
// what it has installed.
func Script(c Config) ([]byte, error) {
	var out bytes.Buffer
	err := script.Execute(&out, map[string]any{
		"Host": c.Address.Host, "Port": c.Address.Port, "KnownHost": c.Address.knownHost(c.HostKey), "URL": c.URL,
		"Dial": strings.Join(Dial{KeyFile: "$key", KnownHosts: "$known_hosts", Host: "$hop_host", Port: c.Address.Port, SSHD: "$sshd_target"}.Command(), " "),
	})
	return out.Bytes(), err
}

// quote makes s one word of a shell command that stands for exactly s.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
