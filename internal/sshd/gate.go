package sshd

import (
	"net"
	"net/netip"
	"slices"
	"sync"
)

const (
	maxWaiting          = 100
	maxWaitingPerSource = 10
)

// gate limits how many connections there are that have not proved who they are.
// One source gets a share of the places. When all are taken, the one that has
// been waiting longest makes room: turning the new one away instead would let
// ten addresses keep every machine out.
type gate struct {
	mu      sync.Mutex
	waiting []*visitor // oldest first
}

type visitor struct {
	conn   net.Conn
	source netip.Prefix
}

// enter admits conn, or tells the caller to close it. The caller calls leave
// once it is known who it is, or that nobody will ever know.
func (g *gate) enter(conn net.Conn) (leave func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	v := &visitor{conn, sourceOf(conn.RemoteAddr())}
	same := 0
	for _, w := range g.waiting {
		if w.source == v.source {
			same++
		}
	}
	if same >= maxWaitingPerSource {
		return nil, false
	}
	if len(g.waiting) >= maxWaiting {
		go g.waiting[0].conn.Close()
		g.waiting = slices.Delete(g.waiting, 0, 1)
	}
	g.waiting = append(g.waiting, v)
	return func() { g.leave(v) }, true
}

func (g *gate) leave(v *visitor) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if i := slices.Index(g.waiting, v); i >= 0 {
		g.waiting = slices.Delete(g.waiting, i, i+1)
	}
}

// sourceOf is an IPv4 address, or an IPv6 network: whoever has one of those has
// all its addresses.
func sourceOf(a net.Addr) netip.Prefix {
	tcp, ok := a.(*net.TCPAddr)
	if !ok {
		return netip.Prefix{}
	}
	ip := tcp.AddrPort().Addr().Unmap().WithZone("")
	bits := 64
	if ip.Is4() {
		bits = 32
	}
	prefix, err := ip.Prefix(bits)
	if err != nil { // not an address at all
		return netip.Prefix{}
	}
	return prefix
}
