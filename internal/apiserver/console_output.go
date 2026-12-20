package apiserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Amrzxk/nephos/internal/apiserver/generated"
	"github.com/Amrzxk/nephos/internal/compute"
	"github.com/Amrzxk/nephos/internal/model"
)

// consoleOutputLimit is EC2's: GetConsoleOutput returns the most recent 64 KB.
const consoleOutputLimit = 64 << 10

// ConsoleOutputSource finds an instance's runtime and reads its console.
type ConsoleOutputSource interface {
	Lookup(context.Context, compute.Identity) (compute.Reference, error)
	compute.ConsoleReader
}

// WithConsoleOutput enables GET .../console-output.
func WithConsoleOutput(source ConsoleOutputSource) Option {
	return func(s *server) { s.consoleOutput = source }
}

func (s *server) GetInstanceConsoleOutput(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, id generated.ResourceID) {
	if !checkWorkspace(w, workspace) || !s.checkInstances(w) {
		return
	}
	if s.consoleOutput == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "ServiceUnavailable", "console output is not available", "")
		return
	}
	instance, err := s.instances.Get(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if instance.State == model.InstanceTerminated {
		writeAPIError(w, http.StatusConflict, "IncorrectInstanceState", "a terminated instance has no console output; its container is gone", id)
		return
	}
	output := []byte{}
	ref, err := s.consoleOutput.Lookup(r.Context(), compute.Identity{WorkspaceID: instance.WorkspaceID, InstanceID: instance.ID})
	switch {
	case errors.Is(err, compute.ErrNotFound):
		// Not created yet (or already removed while terminating): nothing printed.
	case err != nil:
		consoleOutputUnavailable(w, id, err)
		return
	default:
		output, err = s.consoleOutput.ConsoleOutput(r.Context(), ref, consoleOutputLimit)
		if err != nil {
			consoleOutputUnavailable(w, id, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, generated.ConsoleOutput{InstanceId: id, Output: consoleText(output), Timestamp: time.Now().UTC()})
}

func consoleOutputUnavailable(w http.ResponseWriter, id string, err error) {
	slog.Warn("reading console output failed", "instance_id", id, "error", err)
	writeAPIError(w, http.StatusServiceUnavailable, "ServiceUnavailable", "console output could not be read; retry", id)
}

// consoleText drops a multi-byte character the 64 KiB cut split at the start
// and replaces any other invalid UTF-8, so the JSON string is exact text.
func consoleText(output []byte) string {
	for n := 1; n < utf8.UTFMax && len(output) > 0 && !utf8.RuneStart(output[0]); n++ {
		output = output[1:]
	}
	return strings.ToValidUTF8(string(output), "\uFFFD")
}
