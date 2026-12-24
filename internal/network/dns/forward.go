package dns

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	maxMessageBytes   = 65535
	upstreamTimeout   = 2 * time.Second
	upstreamsPerQuery = 2
)

// forwarder sends queries on to the appliance's resolvers. It runs outside
// the VPC's namespace, so it needs no internet gateway, as in AWS.
type forwarder struct {
	servers func() ([]netip.AddrPort, error)
	timeout time.Duration
}

// systemServers reads the resolvers that Docker gave the appliance. They are
// read for each query, because Docker rewrites the file when they change.
func systemServers() ([]netip.AddrPort, error) {
	data, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return nil, fmt.Errorf("read the appliance's resolvers: %w", err)
	}
	return parseServers(data), nil
}

func parseServers(resolvConf []byte) []netip.AddrPort {
	var servers []netip.AddrPort
	lines := bufio.NewScanner(bytes.NewReader(resolvConf))
	for lines.Scan() && len(servers) < upstreamsPerQuery {
		fields := strings.Fields(lines.Text())
		if len(fields) < 2 || fields[0] != "nameserver" {
			continue
		}
		if address, err := netip.ParseAddr(fields[1]); err == nil {
			servers = append(servers, netip.AddrPortFrom(address, 53))
		}
	}
	return servers
}

// exchange returns the first valid upstream response to query, over the
// network the query came in on ("udp" or "tcp").
func (f *forwarder) exchange(ctx context.Context, network string, query []byte) ([]byte, error) {
	servers, err := f.servers()
	if err != nil {
		return nil, err
	}
	errs := []error{errors.New("no upstream resolver answered")}
	for _, server := range servers {
		response, err := f.ask(ctx, network, server, query)
		if err == nil {
			return response, nil
		}
		errs = append(errs, err)
		if ctx.Err() != nil {
			break
		}
	}
	return nil, errors.Join(errs...)
}

func (f *forwarder) ask(ctx context.Context, network string, server netip.AddrPort, query []byte) (response []byte, err error) {
	ctx, cancel := context.WithTimeout(ctx, f.timeout)
	defer cancel()
	var random [2]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, fmt.Errorf("choose a query ID: %w", err)
	}
	// A fresh ID and a fresh source port, so that nobody can answer for the
	// upstream by knowing what the instance sent.
	outgoing := withID(query, binary.BigEndian.Uint16(random[:]))
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, network, server.String())
	if err != nil {
		return nil, fmt.Errorf("reach upstream resolver %s: %w", server, err)
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	if network == "tcp" {
		response, err = exchangeTCP(conn, outgoing)
	} else {
		response, err = exchangeUDP(conn, outgoing)
	}
	if err != nil {
		return nil, fmt.Errorf("ask upstream resolver %s: %w", server, err)
	}
	return withID(response, messageID(query)), nil
}

func exchangeTCP(conn net.Conn, query []byte) ([]byte, error) {
	if err := writeFramed(conn, query); err != nil {
		return nil, err
	}
	response, err := readFramed(conn)
	if err == nil && !answers(query, response) {
		return nil, errors.New("the response does not match the query")
	}
	return response, err
}

func exchangeUDP(conn net.Conn, query []byte) ([]byte, error) {
	if _, err := conn.Write(query); err != nil {
		return nil, err
	}
	buffer := make([]byte, maxMessageBytes)
	for {
		n, err := conn.Read(buffer)
		if err != nil {
			return nil, err
		}
		// A stray or forged packet must not end the wait for the real one.
		if answers(query, buffer[:n]) {
			return append([]byte(nil), buffer[:n]...), nil
		}
	}
}

// answers reports whether response belongs to query: same ID and question.
func answers(query, response []byte) bool {
	if len(response) < headerLength || messageID(query) != messageID(response) {
		return false
	}
	var sent, received dnsmessage.Parser
	if _, err := sent.Start(query); err != nil {
		return false
	}
	header, err := received.Start(response)
	if err != nil || !header.Response {
		return false
	}
	question, err := sent.Question()
	if err != nil {
		return false
	}
	echoed, err := received.Question()
	if errors.Is(err, dnsmessage.ErrSectionDone) {
		// Some servers leave the question out of an error response.
		return header.RCode != dnsmessage.RCodeSuccess
	}
	return err == nil && question.Type == echoed.Type && question.Class == echoed.Class &&
		strings.EqualFold(question.Name.String(), echoed.Name.String())
}

// DNS over TCP puts the length in two bytes before each message.
func readFramed(r io.Reader) ([]byte, error) {
	var length [2]byte
	if _, err := io.ReadFull(r, length[:]); err != nil {
		return nil, err
	}
	message := make([]byte, binary.BigEndian.Uint16(length[:]))
	_, err := io.ReadFull(r, message)
	return message, err
}

func writeFramed(w io.Writer, message []byte) error {
	if len(message) > maxMessageBytes {
		return errors.New("DNS message is too long")
	}
	framed := binary.BigEndian.AppendUint16(make([]byte, 0, len(message)+2), uint16(len(message))) //nolint:gosec // bounded above
	_, err := w.Write(append(framed, message...))
	return err
}
