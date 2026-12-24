package vpcsvc

import (
	"net"
	"net/netip"
	"sync"
)

// maxConnectionsPerSource keeps one instance that loops on its metadata from
// taking the daemon's time away from the others.
const maxConnectionsPerSource = 32

// limitedListener closes connections beyond a limit per source address.
type limitedListener struct {
	net.Listener
	limit int
	mu    sync.Mutex
	open  map[netip.Addr]int
}

func newLimitedListener(listener net.Listener, limit int) *limitedListener {
	return &limitedListener{Listener: listener, limit: limit, open: make(map[netip.Addr]int)}
}

func (l *limitedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		tcp, isTCP := conn.(*net.TCPConn)
		source, err := netip.ParseAddrPort(conn.RemoteAddr().String())
		if !isTCP || err != nil || !l.acquire(source.Addr()) {
			_ = conn.Close()
			continue
		}
		return &limitedConn{TCPConn: tcp, release: sync.OnceFunc(func() { l.release(source.Addr()) })}, nil
	}
}

func (l *limitedListener) acquire(source netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open[source] >= l.limit {
		return false
	}
	l.open[source]++
	return true
}

func (l *limitedListener) release(source netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.open[source]--
	if l.open[source] <= 0 {
		delete(l.open, source)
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
