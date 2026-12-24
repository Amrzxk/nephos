package vpcsvc

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/Amrzxk/nephos/internal/lifecycle"
	"github.com/Amrzxk/nephos/internal/network/imds"
)

// server is one VPC's listener with everything that uses it.
type server struct {
	inode  uint64
	cancel context.CancelFunc
	done   chan struct{}
}

// serve runs handler on listener until lifetime ends or stop is called. The
// registry keeps the reference until the socket is closed and every request
// has returned, so neither the leak checker nor shutdown can miss it.
// stoppedItself runs only when serving ends for another reason.
func serve(lifetime context.Context, identity string, listener net.Listener, inode uint64, handler http.Handler, stoppedItself func()) *server {
	ctx, cancel := context.WithCancel(lifetime)
	s := &server{inode: inode, cancel: cancel, done: make(chan struct{})}
	release := func() {}
	if registry := lifecycle.ContextRegistry(lifetime); registry != nil {
		release = registry.Track("default", "vpc-service", identity, cancel)
	}
	requests := &requestGroup{handler: handler}
	// The callers are learners' instances: bound what one can hold open.
	httpServer := &http.Server{
		Handler:           requests,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ConnContext:       imds.WithConn,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug),
	}
	go func() {
		stopClosing := context.AfterFunc(ctx, func() { _ = httpServer.Close() })
		err := httpServer.Serve(newLimitedListener(listener, maxConnectionsPerSource))
		itself := ctx.Err() == nil
		cancel()
		stopClosing()
		_ = httpServer.Close()
		requests.drain()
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

// stop returns once the socket is closed and no request is running.
func (s *server) stop(ctx context.Context) error {
	s.cancel()
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// requestGroup joins running requests: http.Server.Close does not wait for
// them, and they use the store.
type requestGroup struct {
	handler http.Handler
	mu      sync.Mutex
	closed  bool
	running sync.WaitGroup
}

func (g *requestGroup) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	g.running.Add(1)
	g.mu.Unlock()
	defer g.running.Done()
	g.handler.ServeHTTP(w, r)
}

func (g *requestGroup) drain() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
	g.running.Wait()
}
