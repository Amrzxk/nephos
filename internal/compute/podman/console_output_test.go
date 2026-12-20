package podman

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Amrzxk/nephos/internal/compute"
)

func frame(stream byte, payload string) []byte {
	header := []byte{stream, 0, 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(header[4:], uint32(len(payload)))
	return append(header, payload...)
}

func TestCopyLogStream(t *testing.T) {
	framed := append(frame(1, "systemd 255 running\r\n"), frame(2, "Welcome to Ubuntu\r\n")...)
	for _, tc := range []struct {
		name    string
		in      []byte
		want    string
		wantErr bool
	}{
		{name: "empty", in: nil, want: ""},
		{name: "framed", in: framed, want: "systemd 255 running\r\nWelcome to Ubuntu\r\n"},
		{name: "raw tty", in: []byte("systemd 255 running\r\n[  OK  ] Started.\r\n"), want: "systemd 255 running\r\n[  OK  ] Started.\r\n"},
		{name: "raw shorter than a header", in: []byte("ok\n"), want: "ok\n"},
		{name: "truncated frame", in: framed[:len(framed)-3], wantErr: true},
		{name: "garbage after a frame", in: append(frame(1, "a"), []byte("zzzzzzzzzz")...), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := copyLogStream(&out, bytes.NewReader(tc.in))
			if (err != nil) != tc.wantErr || !tc.wantErr && out.String() != tc.want {
				t.Fatalf("got %q err=%v, want %q err=%v", out.String(), err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestTailBufferKeepsTheMostRecentBytes(t *testing.T) {
	tail := &tailBuffer{limit: 8}
	var all strings.Builder
	for i := 0; i < 100; i++ {
		chunk := strings.Repeat(string(rune('a'+i%26)), 3)
		all.WriteString(chunk)
		_, _ = tail.Write([]byte(chunk))
		if len(tail.buf) > 2*tail.limit {
			t.Fatalf("buffer grew to %d bytes", len(tail.buf))
		}
	}
	want := all.String()[all.Len()-8:]
	if got := string(tail.Bytes()); got != want {
		t.Fatalf("tail=%q, want %q", got, want)
	}
	short := &tailBuffer{limit: 64}
	_, _ = short.Write([]byte("boot"))
	if got := string(short.Bytes()); got != "boot" {
		t.Fatalf("short tail=%q", got)
	}
}

func TestStartMarksUndiagnosedConmonFailure(t *testing.T) {
	for _, tc := range []struct {
		name, detail string
		undiagnosed  bool
	}{
		{"conmon without logs", `{"cause":"readObjectStart","message":"container create failed (no logs from conmon): conmon bytes \"\"","response":500}`, true},
		{"hook error", `{"cause":"OCI runtime error","message":"crun: error executing hook ` + "`/usr/local/bin/nephos-hook`" + ` (exit code: 1)","response":500}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket := unixServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(ownedInspect())
					return
				}
				http.Error(w, tc.detail, http.StatusInternalServerError)
			}))
			err := New(socket).Start(context.Background(), testReference)
			if err == nil || errors.Is(err, compute.ErrStartUndiagnosed) != tc.undiagnosed {
				t.Fatalf("err=%v, undiagnosed want %v", err, tc.undiagnosed)
			}
		})
	}
}
