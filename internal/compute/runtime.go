// Package compute defines the instance runtime boundary. Implementations never
// import the control-plane service or HTTP API.
package compute

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
)

// RuntimeID is an opaque identity supplied by the local container runtime.
type RuntimeID string

// Identity is the desired instance identity against which observations are checked.
type Identity struct {
	WorkspaceID string
	InstanceID  string
}

// Reference binds an observed, immutable runtime ID to its expected owner.
type Reference struct {
	Identity Identity
	ID       RuntimeID
}

// CreateResult distinguishes a newly allocated root from retained discovery.
type CreateResult struct {
	Reference Reference
	Created   bool
}

// ObservedContainer includes ambiguous Nephos-marked candidates. Managed is
// strict ownership proof, not just a matching name or label subset.
type ObservedContainer struct {
	Reference      Reference
	Name           string
	Managed        bool
	OwnershipError string
}

// ErrNotFound means authoritative inspection found no expected container.
// Inspection failures and ownership collisions must never return this error.
var ErrNotFound = errors.New("expected runtime container not found")

// ErrUncertainEffect means a submitted mutation has no authoritative reply.
// Cancellation/transport failure is not evidence that external work stopped.
var ErrUncertainEffect = errors.New("runtime mutation completion is uncertain")

// ErrInspectionUnavailable means required runtime observations cannot be
// trusted. It is systemic, unlike authoritative absence/ownership rejection.
var ErrInspectionUnavailable = errors.New("required runtime inspection is unavailable")

// ErrStartUndiagnosed means a start failed without a usable diagnostic. With
// a console TTY, Podman reports a repeated createRuntime hook failure only as
// "no logs from conmon"; the first attempt carries the hook's message, so a
// caller should keep an earlier reason rather than replace it with this one.
var ErrStartUndiagnosed = errors.New("runtime start failed without a diagnostic")

// Status is the observed runtime state, not desired SQLite state.
type Status struct {
	Running bool
	PID     int
}

// ExecRequest describes a command attached to an instance console.
type ExecRequest struct {
	Command    []string
	TTY        bool
	Rows, Cols uint16
}

// ExecSession owns one attached command stream and its eventual exit status.
type ExecSession interface {
	Stdin() io.WriteCloser
	Stdout() io.Reader
	Stderr() io.Reader
	Resize(ctx context.Context, rows, cols uint16) error
	Wait(ctx context.Context) (int, error)
	Close() error
}

// ConsoleReader reads the console output a runtime captured for an instance.
// It is read-only and separate from Runtime, which reconciliation mutates.
type ConsoleReader interface {
	ConsoleOutput(ctx context.Context, ref Reference, limit int) ([]byte, error)
}

// Runtime is the small container lifecycle boundary used by reconciliation.
type Runtime interface {
	EnsureImage(ctx context.Context, ref string) error
	Inventory(ctx context.Context) ([]ObservedContainer, error)
	Lookup(ctx context.Context, identity Identity) (Reference, error)
	Create(ctx context.Context, instance model.Instance) (CreateResult, error)
	Start(ctx context.Context, ref Reference) error
	Stop(ctx context.Context, ref Reference, timeout time.Duration) error
	Delete(ctx context.Context, ref Reference) error
	Inspect(ctx context.Context, ref Reference) (Status, error)
	Exec(ctx context.Context, ref Reference, req ExecRequest) (ExecSession, error)
}
