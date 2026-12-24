package imds

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Service holds what every VPC's metadata listener shares.
type Service struct {
	source Source
	tokens *tokens
}

// New creates the metadata service with a fresh token key.
func New(source Source) (*Service, error) {
	tokens, err := newTokens(time.Now)
	if err != nil {
		return nil, err
	}
	return &Service{source: source, tokens: tokens}, nil
}

// Handler answers the instances of one VPC. The server that uses it must set
// ConnContext to WithConn, or no IMDSv2 token can be issued.
func (s *Service) Handler(vpcID string) http.Handler {
	return &handler{vpcID: vpcID, source: s.source, tokens: s.tokens, hopLimit: setHopLimit}
}

type connKey struct{}

// WithConn keeps the connection reachable from its requests.
func WithConn(ctx context.Context, conn net.Conn) context.Context {
	return context.WithValue(ctx, connKey{}, conn)
}

// setHopLimit lowers the TTL of everything the connection sends from now on.
// The kernel reads the TTL whenever it sends a segment, retransmissions
// included, so restoring it after the response would let the token through.
func setHopLimit(r *http.Request, hops int) error {
	conn, ok := r.Context().Value(connKey{}).(syscall.Conn)
	if !ok {
		return errors.New("metadata connection is not a socket")
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return fmt.Errorf("open metadata connection: %w", err)
	}
	var optionErr error
	err = raw.Control(func(fd uintptr) {
		optionErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_TTL, hops)
	})
	if err := errors.Join(err, optionErr); err != nil {
		return fmt.Errorf("set the token response hop limit to %d: %w", hops, err)
	}
	return nil
}
