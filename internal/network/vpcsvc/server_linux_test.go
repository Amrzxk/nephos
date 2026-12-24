package vpcsvc

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/Amrzxk/nephos/internal/lifecycle"
)

func startServer(lifetime context.Context, t *testing.T, handler http.Handler, itself func()) (*server, net.Listener) {
	t.Helper()
	var config net.ListenConfig
	listener, err := config.Listen(lifetime, "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return serve(lifetime, "services:vpc-a", 7, []part{newHTTPPart(listener, handler)}, itself), listener
}

// Deleting a VPC, resetting and shutting down all rely on this: once stop
// returns, nothing still uses the socket or the store, and only then is the
// registry reference released.
func TestStopJoinsRunningRequests(t *testing.T) {
	for _, end := range []string{"stop", "drain", "lifetime"} {
		t.Run(end, func(t *testing.T) {
			registry := lifecycle.NewRegistry()
			lifetime, cancel := context.WithCancel(lifecycle.WithRegistry(context.Background(), registry))
			defer cancel()
			entered, finish := make(chan struct{}), make(chan struct{})
			s, listener := startServer(lifetime, t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				close(entered)
				<-r.Context().Done()
				<-finish
			}), func() { t.Error("a requested stop was reported as a failure") })
			go func() {
				request, _ := http.NewRequestWithContext(lifetime, http.MethodGet, "http://"+listener.Addr().String(), http.NoBody)
				if response, err := http.DefaultClient.Do(request); err == nil {
					_ = response.Body.Close()
				}
			}()
			<-entered
			if !s.serving() || len(registry.Outstanding("default")) != 1 {
				t.Fatalf("serving=%v outstanding=%v", s.serving(), registry.Outstanding("default"))
			}
			ended := make(chan error, 1)
			go func() {
				ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
				defer stop()
				switch end {
				case "stop":
					ended <- s.stop(ctx)
				case "drain":
					ended <- registry.Drain(ctx, "default")
				case "lifetime":
					cancel()
					<-s.done
					ended <- nil
				}
			}()
			select {
			case err := <-ended:
				t.Fatalf("ended with a request still running: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
			close(finish)
			if err := <-ended; err != nil {
				t.Fatal(err)
			}
			if s.serving() || len(registry.Outstanding("default")) != 0 {
				t.Fatalf("serving=%v outstanding=%v", s.serving(), registry.Outstanding("default"))
			}
		})
	}
}

func TestServiceThatStopsItselfIsReported(t *testing.T) {
	reported := make(chan struct{})
	s, listener := startServer(context.Background(), t, http.NotFoundHandler(), func() { close(reported) })
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reported:
	case <-time.After(5 * time.Second):
		t.Fatal("no report")
	}
	if s.serving() {
		t.Fatal("still marked as serving")
	}
}

func TestConnectionLimitPerSource(t *testing.T) {
	var config net.ListenConfig
	inner, err := config.Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener := newLimitedListener(inner, 2)
	defer listener.Close()
	accepted := make(chan net.Conn, 8)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()
	dial := func(source string) net.Conn {
		dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(source)}, Timeout: 5 * time.Second}
		conn, err := dialer.DialContext(context.Background(), "tcp4", inner.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	dial("127.0.0.1")
	dial("127.0.0.1")
	first, second := <-accepted, <-accepted
	defer second.Close()
	refused := dial("127.0.0.1")
	_ = refused.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := refused.Read(make([]byte, 1)); err == nil || isTimeout(err) {
		t.Fatalf("third connection was not closed: %v", err)
	}
	dial("127.0.0.2") // another instance is unaffected
	defer (<-accepted).Close()
	// Closing twice must free one slot, not two.
	_ = first.Close()
	_ = first.Close()
	dial("127.0.0.1")
	defer (<-accepted).Close()
	again := dial("127.0.0.1")
	_ = again.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := again.Read(make([]byte, 1)); err == nil || isTimeout(err) {
		t.Fatalf("a double close freed two slots: %v", err)
	}
}

func isTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
