package vpcsvc

import (
	"context"
	"io"
	"net"
	"sync"
	"time"
)

const (
	maxDNSQueriesPerSource = 64
	maxDNSQueriesPerVPC    = 256
	dnsConnectionIdle      = 10 * time.Second
	maxDNSQueryBytes       = 4096
)

// resolver answers DNS queries; nil means that a query deserves no response.
type resolver interface {
	Respond(ctx context.Context, network string, query []byte) []byte
	RespondFramed(ctx context.Context, conn io.ReadWriter) error
}

// udpPart serves DNS over UDP. Queries beyond the limits are dropped, as AWS
// does above its packet rate, and the client asks again.
type udpPart struct {
	conn     *net.UDPConn
	resolver resolver
	limit    *sourceLimit // shared by the VPC's UDP sockets
}

func (p *udpPart) run(ctx context.Context) error {
	var running sync.WaitGroup
	defer running.Wait()
	defer p.close()
	buffer := make([]byte, maxDNSQueryBytes)
	for {
		n, source, err := p.conn.ReadFromUDPAddrPort(buffer)
		if err != nil {
			return err
		}
		if !p.limit.acquire(source.Addr()) {
			continue
		}
		query := append([]byte(nil), buffer[:n]...)
		running.Add(1)
		go func() {
			defer running.Done()
			defer p.limit.release(source.Addr())
			if response := p.resolver.Respond(ctx, "udp", query); response != nil {
				_, _ = p.conn.WriteToUDPAddrPort(response, source)
			}
		}()
	}
}

func (p *udpPart) close() { _ = p.conn.Close() }

// tcpPart serves DNS over TCP, which clients use when a response is too long
// for UDP. A connection may carry several queries.
type tcpPart struct {
	listener net.Listener
	resolver resolver
}

func newTCPPart(listener net.Listener, resolver resolver) *tcpPart {
	return &tcpPart{listener: newLimitedListener(listener, maxConnectionsPerSource), resolver: resolver}
}

func (p *tcpPart) run(ctx context.Context) error {
	var running sync.WaitGroup
	defer running.Wait()
	defer p.close()
	for {
		conn, err := p.listener.Accept()
		if err != nil {
			return err
		}
		running.Add(1)
		go func() {
			defer running.Done()
			// The deadline in the past ends a read or write that waits.
			stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
			defer func() { stop(); _ = conn.Close() }()
			for ctx.Err() == nil {
				if conn.SetDeadline(time.Now().Add(dnsConnectionIdle)) != nil || ctx.Err() != nil ||
					p.resolver.RespondFramed(ctx, conn) != nil {
					return
				}
			}
		}()
	}
}

func (p *tcpPart) close() { _ = p.listener.Close() }
