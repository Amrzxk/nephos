package netns

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"

	vnetns "github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
)

// Inode returns the identity of the VPC namespace currently mounted at name.
func Inode(ctx context.Context, name string) (uint64, error) {
	if err := validateName(name); err != nil {
		return 0, err
	}
	path := namespacePath(name)
	if err := requireNamespaceMount(ctx, path); err != nil {
		return 0, err
	}
	identity, err := namespaceMountIdentity(ctx, path)
	return identity.Ino, err
}

// Sockets were opened together in one namespace, whose inode they record.
type Sockets struct {
	Inode uint64
	TCP   []net.Listener
	UDP   []*net.UDPConn
}

// Close closes every socket.
func (s *Sockets) Close() error {
	var errs []error
	for _, listener := range s.TCP {
		errs = append(errs, listener.Close())
	}
	for _, conn := range s.UDP {
		errs = append(errs, conn.Close())
	}
	return errors.Join(errs...)
}

// Listen binds sockets inside a VPC namespace, all of them or none. Only the
// bind runs on a switched thread: a socket stays in the namespace that created
// it, and so do the connections it accepts, so the caller serves on ordinary
// goroutines.
//
// An open socket keeps its namespace alive after the mount is gone. The caller
// registers it and closes it before deleting the namespace.
func Listen(ctx context.Context, name string, tcp, udp []netip.AddrPort) (*Sockets, error) {
	sockets := &Sockets{}
	err := withNamedPin(ctx, name, 0, func(target vnetns.NsHandle) error {
		var stat unix.Stat_t
		if err := unix.Fstat(int(target), &stat); err != nil {
			return fmt.Errorf("identify namespace %s: %w", name, err)
		}
		sockets.Inode = stat.Ino
		return runInPinnedNamespace(ctx, target, func() error { return sockets.open(ctx, tcp, udp) })
	})
	if err != nil {
		return nil, fmt.Errorf("listen in namespace %s: %w", name, errors.Join(err, sockets.Close()))
	}
	return sockets, nil
}

func (s *Sockets) open(ctx context.Context, tcp, udp []netip.AddrPort) error {
	var config net.ListenConfig
	// Go listens with MPTCP by default. IP_TTL, which carries the IMDS hop
	// limit, is a plain TCP socket option.
	config.SetMultipathTCP(false)
	for _, address := range tcp {
		listener, err := config.Listen(ctx, "tcp4", address.String())
		if err != nil {
			return err
		}
		s.TCP = append(s.TCP, listener)
	}
	for _, address := range udp {
		packets, err := config.ListenPacket(ctx, "udp4", address.String())
		if err != nil {
			return err
		}
		conn, ok := packets.(*net.UDPConn)
		if !ok {
			return errors.Join(fmt.Errorf("UDP socket on %s has type %T", address, packets), packets.Close())
		}
		s.UDP = append(s.UDP, conn)
	}
	return nil
}
