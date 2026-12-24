package vpcsvc

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/Amrzxk/nephos/internal/lifecycle"
)

// echoResolver answers with the query itself. A query "wait" takes until the
// context ends and a little longer, as a store read would.
type echoResolver struct{ waiting chan struct{} }

func (r *echoResolver) Respond(ctx context.Context, network string, query []byte) []byte {
	switch string(query) {
	case "wait":
		r.waiting <- struct{}{}
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond)
	case "ignore":
		return nil
	}
	return append([]byte(network+":"), query...)
}

func (r *echoResolver) RespondFramed(ctx context.Context, conn io.ReadWriter) error {
	var length [2]byte
	if _, err := io.ReadFull(conn, length[:]); err != nil {
		return err
	}
	query := make([]byte, binary.BigEndian.Uint16(length[:]))
	if _, err := io.ReadFull(conn, query); err != nil {
		return err
	}
	_, err := conn.Write(r.Respond(ctx, "tcp", query))
	return err
}

func dnsServer(t *testing.T, limit *sourceLimit) (*server, *echoResolver, *lifecycle.Registry, netip.AddrPort, string) {
	t.Helper()
	udp, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:0")))
	if err != nil {
		t.Fatal(err)
	}
	var config net.ListenConfig
	tcp, err := config.Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	registry := lifecycle.NewRegistry()
	echo := &echoResolver{waiting: make(chan struct{}, 8)}
	s := serve(lifecycle.WithRegistry(context.Background(), registry), "services:vpc-a", 7,
		[]part{&udpPart{conn: udp, resolver: echo, limit: limit}, newTCPPart(tcp, echo)}, func() {})
	t.Cleanup(func() { _ = s.stop(context.Background()) })
	return s, echo, registry, netip.MustParseAddrPort(udp.LocalAddr().String()), tcp.Addr().String()
}

func dial(t *testing.T, network, address string) net.Conn {
	t.Helper()
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(context.Background(), network, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func ask(t *testing.T, conn net.Conn, query string, wait time.Duration) (string, error) {
	t.Helper()
	if _, err := io.WriteString(conn, query); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(wait))
	buffer := make([]byte, 512)
	n, err := conn.Read(buffer)
	return string(buffer[:n]), err
}

func TestDNSOverBothProtocolsAndStop(t *testing.T) {
	s, echo, registry, udp, tcp := dnsServer(t, newSourceLimit(4, 8))
	packets := dial(t, "udp4", udp.String())
	if got, err := ask(t, packets, "hi", 5*time.Second); err != nil || got != "udp:hi" {
		t.Fatalf("UDP: %q, %v", got, err)
	}
	if got, err := ask(t, packets, "ignore", 50*time.Millisecond); err == nil {
		t.Fatalf("a query that deserves no response got %q", got)
	}
	stream := dial(t, "tcp4", tcp)
	for range 2 { // one connection carries several queries
		if got, err := ask(t, stream, "\x00\x02hi", 5*time.Second); err != nil || got != "tcp:hi" {
			t.Fatalf("TCP: %q, %v", got, err)
		}
	}
	// One request runs on each protocol, and one connection is idle.
	for conn, query := range map[net.Conn]string{packets: "wait", dial(t, "tcp4", tcp): "\x00\x04wait"} {
		if _, err := io.WriteString(conn, query); err != nil {
			t.Fatal(err)
		}
		<-echo.waiting
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.stop(ctx); err != nil || s.serving() || len(registry.Outstanding("default")) != 0 {
		t.Fatalf("stop: %v, serving=%v, outstanding=%v", err, s.serving(), registry.Outstanding("default"))
	}
	var dialer net.Dialer
	if conn, err := dialer.DialContext(ctx, "tcp4", tcp); err == nil {
		_ = conn.Close()
		t.Fatal("the TCP socket is still open")
	}
}

// One instance that floods the resolver must not silence it for the others.
func TestDNSLimitsPerSource(t *testing.T) {
	_, echo, _, udp, _ := dnsServer(t, newSourceLimit(2, 3))
	loud := dial(t, "udp4", udp.String())
	for range 2 {
		if _, err := io.WriteString(loud, "wait"); err != nil {
			t.Fatal(err)
		}
		<-echo.waiting
	}
	if got, err := ask(t, loud, "hi", 100*time.Millisecond); err == nil {
		t.Fatalf("a third query of one source was answered: %q", got)
	}
	other := net.Dialer{LocalAddr: net.UDPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.2:0"))}
	quiet, err := other.DialContext(context.Background(), "udp4", udp.String())
	if err != nil {
		t.Fatal(err)
	}
	defer quiet.Close()
	if got, err := ask(t, quiet, "hi", 5*time.Second); err != nil || got != "udp:hi" {
		t.Fatalf("another source: %q, %v", got, err)
	}
}

// The parts of a VPC end together, so its reconcile replaces all of them.
func TestOnePartEndingStopsTheOthers(t *testing.T) {
	udp, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:0")))
	if err != nil {
		t.Fatal(err)
	}
	broken := &brokenPart{}
	reported := make(chan struct{})
	s := serve(context.Background(), "services:vpc-a", 7, []part{&udpPart{conn: udp, resolver: &echoResolver{}, limit: newSourceLimit(1, 1)}, broken}, func() { close(reported) })
	select {
	case <-reported:
	case <-time.After(5 * time.Second):
		t.Fatal("no report")
	}
	if s.serving() {
		t.Fatal("still serving")
	}
	if _, err := udp.Write([]byte("x")); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("the other socket is open: %v", err)
	}
}

type brokenPart struct{}

func (*brokenPart) run(context.Context) error { return errors.New("broken") }
func (*brokenPart) close()                    {}
