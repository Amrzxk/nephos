package vpcsvc

import (
	"context"
	"log/slog"
	"sync"

	"github.com/Amrzxk/nephos/internal/lifecycle"
)

// part serves one socket. run returns only once the socket is closed and
// every request has returned; close makes it return.
type part interface {
	run(ctx context.Context) error
	close()
}

// server is one VPC's sockets with everything that uses them. They live and
// end together, so a VPC never offers half of its services.
type server struct {
	inode  uint64
	cancel context.CancelFunc
	done   chan struct{}
}

// serve runs parts until lifetime ends, stop is called, or one of them ends.
// The registry keeps the reference until all have returned, so neither the
// leak checker nor shutdown can miss one. stoppedItself runs only when
// serving ends for a reason of its own.
func serve(lifetime context.Context, identity string, inode uint64, parts []part, stoppedItself func()) *server {
	ctx, cancel := context.WithCancel(lifetime)
	s := &server{inode: inode, cancel: cancel, done: make(chan struct{})}
	release := func() {}
	if registry := lifecycle.ContextRegistry(lifetime); registry != nil {
		release = registry.Track("default", "vpc-service", identity, cancel)
	}
	ended := make(chan error, len(parts))
	var running sync.WaitGroup
	for _, p := range parts {
		running.Go(func() { ended <- p.run(ctx) })
	}
	context.AfterFunc(ctx, func() {
		for _, p := range parts {
			p.close()
		}
	})
	go func() {
		err := <-ended
		itself := ctx.Err() == nil
		cancel()
		running.Wait()
		release()
		close(s.done)
		if itself {
			slog.Error("VPC service stopped by itself; its VPC will be reconciled", slog.String("service", identity), slog.Any("error", err))
			stoppedItself()
		}
	}()
	return s
}

func (s *server) serving() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

// stop returns once every socket is closed and no request is running.
func (s *server) stop(ctx context.Context) error {
	s.cancel()
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// requestGroup joins running requests: closing a socket does not wait for
// them, and they use the store.
type requestGroup struct {
	mu      sync.Mutex
	closed  bool
	running sync.WaitGroup
}

// enter reports whether the request may run; if so, leave must follow.
func (g *requestGroup) enter() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return false
	}
	g.running.Add(1)
	return true
}

func (g *requestGroup) leave() { g.running.Done() }

func (g *requestGroup) drain() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
	g.running.Wait()
}
