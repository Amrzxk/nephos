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

// Listen binds a TCP listener inside a VPC namespace and returns it with that
// namespace's inode. Only the bind runs on a switched thread: a socket stays
// in the namespace that created it, and so do the connections it accepts, so
// the caller serves on ordinary goroutines.
//
// An open listener keeps its namespace alive after the mount is gone. The
// caller registers it and closes it before deleting the namespace.
func Listen(ctx context.Context, name string, address netip.AddrPort) (net.Listener, uint64, error) {
	var listener net.Listener
	var inode uint64
	err := withNamedPin(ctx, name, 0, func(target vnetns.NsHandle) error {
		var stat unix.Stat_t
		if err := unix.Fstat(int(target), &stat); err != nil {
			return fmt.Errorf("identify namespace %s: %w", name, err)
		}
		inode = stat.Ino
		return runInPinnedNamespace(ctx, target, func() error {
			var config net.ListenConfig
			// Go listens with MPTCP by default. IP_TTL, which carries the IMDS
			// hop limit, is a plain TCP socket option.
			config.SetMultipathTCP(false)
			var err error
			listener, err = config.Listen(ctx, "tcp4", address.String())
			return err
		})
	})
	if err != nil {
		if listener != nil {
			err = errors.Join(err, listener.Close())
		}
		return nil, 0, fmt.Errorf("listen on %s in namespace %s: %w", address, name, err)
	}
	return listener, inode, nil
}
