package podman

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Amrzxk/nephos/internal/compute"
)

var _ compute.ConsoleReader = (*Client)(nil)

// maxConsoleRead bounds how much of a log one request reads. The appliance
// caps each log far below this (containers.conf log_size_max).
const maxConsoleRead = 32 << 20

// ConsoleOutput returns at most limit trailing bytes of the console Podman
// captured for a verified instance. Instances get a console TTY at create;
// instances created before that have no console and return nothing.
func (c *Client) ConsoleOutput(ctx context.Context, ref compute.Reference, limit int) ([]byte, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("console output requires a positive limit")
	}
	if _, err := c.inspectOwned(ctx, ref); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	path := "/containers/" + string(ref.ID) + "/logs?stdout=true&stderr=true"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://podman"+apiPath+path, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("podman GET %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, &APIError{Status: resp.StatusCode, Method: http.MethodGet, Path: path, Detail: strings.TrimSpace(string(detail))}
	}
	tail := &tailBuffer{limit: limit}
	if err := copyLogStream(tail, io.LimitReader(resp.Body, maxConsoleRead)); err != nil {
		return nil, fmt.Errorf("read console output: %w", err)
	}
	return tail.Bytes(), nil
}

// copyLogStream copies a libpod log stream into w. The stream is either
// multiplexed (an 8-byte header per frame: stream type, three zero bytes and
// a big-endian length) or raw; the first header decides.
func copyLogStream(w io.Writer, r io.Reader) error {
	header := make([]byte, 8)
	n, err := io.ReadFull(r, header)
	if errors.Is(err, io.EOF) {
		return nil
	}
	short := errors.Is(err, io.ErrUnexpectedEOF)
	if short || err == nil && !isFrameHeader(header) {
		if _, werr := w.Write(header[:n]); werr != nil {
			return werr
		}
		if short {
			return nil
		}
		_, err = io.Copy(w, r)
		return err
	}
	if err != nil {
		return err
	}
	for {
		if !isFrameHeader(header) {
			return fmt.Errorf("malformed log frame header")
		}
		if _, err := io.CopyN(w, r, int64(binary.BigEndian.Uint32(header[4:]))); err != nil {
			return fmt.Errorf("truncated log frame: %w", err)
		}
		if _, err := io.ReadFull(r, header); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return fmt.Errorf("truncated log frame header: %w", err)
		}
	}
}

func isFrameHeader(header []byte) bool {
	return header[0] <= 2 && header[1] == 0 && header[2] == 0 && header[3] == 0
}

// tailBuffer keeps only the last limit bytes written, in bounded memory.
type tailBuffer struct {
	limit int
	buf   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > 2*t.limit {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-t.limit:]...)
	}
	return len(p), nil
}

// Bytes returns the retained tail.
func (t *tailBuffer) Bytes() []byte {
	if len(t.buf) > t.limit {
		return bytes.Clone(t.buf[len(t.buf)-t.limit:])
	}
	return bytes.Clone(t.buf)
}
