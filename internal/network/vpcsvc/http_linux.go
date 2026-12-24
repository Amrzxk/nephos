package vpcsvc

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/Amrzxk/nephos/internal/network/imds"
)

// httpPart serves the metadata service.
type httpPart struct {
	listener net.Listener
	handler  http.Handler
	requests requestGroup
	server   *http.Server
}

func newHTTPPart(listener net.Listener, handler http.Handler) *httpPart {
	p := &httpPart{listener: newLimitedListener(listener, maxConnectionsPerSource), handler: handler}
	// The callers are learners' instances: bound what one can hold open.
	p.server = &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
		ConnContext:       imds.WithConn,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug),
	}
	return p
}

func (p *httpPart) run(ctx context.Context) error {
	p.server.BaseContext = func(net.Listener) context.Context { return ctx }
	err := p.server.Serve(p.listener)
	p.close()
	p.requests.drain()
	return err
}

// close also closes the listener itself, because a server that is closed
// before it serves never does.
func (p *httpPart) close() {
	_ = p.server.Close()
	_ = p.listener.Close()
}

func (p *httpPart) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !p.requests.enter() {
		return
	}
	defer p.requests.leave()
	p.handler.ServeHTTP(w, r)
}
