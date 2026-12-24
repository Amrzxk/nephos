package dns

import (
	"bytes"
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// upstream is a fake resolver on both protocols. reply returns the packets to
// send for one query.
func upstream(t *testing.T, reply func(network string, query []byte) [][]byte) netip.AddrPort {
	t.Helper()
	udp, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:0")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = udp.Close() })
	var config net.ListenConfig
	tcp, err := config.Listen(context.Background(), "tcp4", udp.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tcp.Close() })
	go func() {
		buffer := make([]byte, 4096)
		for {
			n, source, err := udp.ReadFromUDPAddrPort(buffer)
			if err != nil {
				return
			}
			for _, packet := range reply("udp", slices.Clone(buffer[:n])) {
				_, _ = udp.WriteToUDPAddrPort(packet, source)
			}
		}
	}()
	go func() {
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return
			}
			if query, err := readFramed(conn); err == nil {
				for _, message := range reply("tcp", query) {
					_ = writeFramed(conn, message)
				}
			}
			_ = conn.Close()
		}
	}()
	return netip.MustParseAddrPort(udp.LocalAddr().String())
}

// answered turns a query into a response with one A record.
func answered(t *testing.T, query []byte, address string, change func(*dnsmessage.Message)) []byte {
	t.Helper()
	var message dnsmessage.Message
	if err := message.Unpack(query); err != nil {
		t.Errorf("upstream got a broken query: %v", err)
		return nil
	}
	message.Response = true
	message.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: message.Questions[0].Name, Class: dnsmessage.ClassINET, TTL: 5},
		Body: &dnsmessage.AResource{A: netip.MustParseAddr(address).As4()}}}
	if change != nil {
		change(&message)
	}
	packed, err := message.Pack()
	if err != nil {
		t.Error(err)
	}
	return packed
}

func forwardTo(servers ...netip.AddrPort) *forwarder {
	return &forwarder{timeout: 300 * time.Millisecond, servers: func() ([]netip.AddrPort, error) { return servers, nil }}
}

func firstAddress(t *testing.T, response []byte) string {
	t.Helper()
	var message dnsmessage.Message
	if err := message.Unpack(response); err != nil {
		t.Fatal(err)
	}
	if message.ID != 0xbeef {
		t.Fatalf("the client's ID was not restored: %x", message.ID)
	}
	if len(message.Answers) == 0 {
		return ""
	}
	body, _ := message.Answers[0].Body.(*dnsmessage.AResource)
	return netip.AddrFrom4(body.A).String()
}

func TestForwarding(t *testing.T) {
	var mu sync.Mutex // UDP and TCP answer on their own goroutines
	ids := make(map[uint16]bool)
	good := upstream(t, func(network string, query []byte) [][]byte {
		mu.Lock()
		ids[messageID(query)] = true
		mu.Unlock()
		if network == "tcp" {
			return [][]byte{answered(t, query, "192.0.2.2", nil)}
		}
		return [][]byte{
			answered(t, query, "198.51.100.1", func(m *dnsmessage.Message) { m.ID++ }),
			answered(t, query, "198.51.100.2", func(m *dnsmessage.Message) {
				m.Questions[0].Name = dnsmessage.MustNewName("evil.example.")
				m.Answers[0].Header.Name = m.Questions[0].Name
			}),
			[]byte("noise"),
			answered(t, query, "192.0.2.1", nil),
		}
	})
	silent := upstream(t, func(string, []byte) [][]byte { return nil })
	message := query(t, "example.com.", typeA, nil)
	original := bytes.Clone(message)
	for name, tc := range map[string]struct {
		network string
		servers []netip.AddrPort
		want    string
	}{
		"UDP skips forged packets":           {"udp", []netip.AddrPort{good}, "192.0.2.1"},
		"TCP":                                {"tcp", []netip.AddrPort{good}, "192.0.2.2"},
		"second server after a silent first": {"udp", []netip.AddrPort{silent, good}, "192.0.2.1"},
	} {
		response, err := forwardTo(tc.servers...).exchange(context.Background(), tc.network, message)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := firstAddress(t, response); got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
	if !bytes.Equal(message, original) {
		t.Error("the client's query was changed")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ids) < 2 {
		t.Errorf("queries reuse the ID: %v", ids)
	}
}

func TestForwardingFailures(t *testing.T) {
	silent := upstream(t, func(string, []byte) [][]byte { return nil })
	service := New(newSource(true, true))
	for name, f := range map[string]*forwarder{"silent": forwardTo(silent), "none": forwardTo()} {
		service.forward = f
		var message dnsmessage.Message
		response := service.Resolver("default", "vpc-a").Respond(context.Background(), "udp", query(t, "example.com.", typeA, nil))
		if err := message.Unpack(response); err != nil || message.RCode != dnsmessage.RCodeServerFailure {
			t.Errorf("%s: %+v, %v", name, message.Header, err)
		}
	}
	// Stopping the VPC's services must not wait for a slow upstream.
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	slow := forwardTo(silent, silent)
	slow.timeout = time.Minute
	started := time.Now()
	if _, err := slow.exchange(ctx, "udp", query(t, "example.com.", typeA, nil)); err == nil || time.Since(started) > 5*time.Second {
		t.Errorf("canceled exchange: %v after %s", err, time.Since(started))
	}
}

func TestParseServers(t *testing.T) {
	config := "# comment\nsearch example.com\nnameserver 192.0.2.53\nnameserver\nnameserver bad\nnameserver 2001:db8::53\nnameserver 192.0.2.54\n"
	var got []string
	for _, server := range parseServers([]byte(config)) {
		got = append(got, server.String())
	}
	if want := "192.0.2.53:53 [2001:db8::53]:53"; strings.Join(got, " ") != want {
		t.Errorf("servers %v, want %s", got, want)
	}
}
