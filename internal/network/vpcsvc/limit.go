package vpcsvc

import (
	"math"
	"net"
	"net/netip"
	"sync"
)

// maxConnectionsPerSource keeps one instance that loops on a service from
// taking the daemon's time away from the others.
const maxConnectionsPerSource = 32

// sourceLimit counts what each source address holds, and all together.
type sourceLimit struct {
	perSource, total int
	mu               sync.Mutex
	held             int
	bySource         map[netip.Addr]int
}

func newSourceLimit(perSource, total int) *sourceLimit {
	return &sourceLimit{perSource: perSource, total: total, bySource: make(map[netip.Addr]int)}
}

func (l *sourceLimit) acquire(source netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held >= l.total || l.bySource[source] >= l.perSource {
		return false
	}
	l.held++
	l.bySource[source]++
	return true
}

func (l *sourceLimit) release(source netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.held--
	l.bySource[source]--
	if l.bySource[source] <= 0 {
		delete(l.bySource, source)
	}
}

// limitedListener closes connections beyond a limit per source address.
type limitedListener struct {
	net.Listener
	limit *sourceLimit
}

func newLimitedListener(listener net.Listener, perSource int) *limitedListener {
	return &limitedListener{Listener: listener, limit: newSourceLimit(perSource, math.MaxInt)}
}

func (l *limitedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		tcp, isTCP := conn.(*net.TCPConn)
		source, err := netip.ParseAddrPort(conn.RemoteAddr().String())
		if !isTCP || err != nil || !l.limit.acquire(source.Addr()) {
			_ = conn.Close()
			continue
		}
		return &limitedConn{TCPConn: tcp, release: sync.OnceFunc(func() { l.limit.release(source.Addr()) })}, nil
	}
}

type limitedConn struct {
	*net.TCPConn
	release func()
}

func (c *limitedConn) Close() error {
	defer c.release()
	return c.TCPConn.Close()
}
