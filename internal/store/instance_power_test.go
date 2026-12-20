package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
)

func powerTestInstance(ctx context.Context, t *testing.T) (*Store, model.Instance) {
	t.Helper()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	seedRecoveryRows(t, s.db)
	i, err := s.GetInstance(ctx, "default", "i-a")
	if err != nil {
		t.Fatal(err)
	}
	if i.StopRequested || i.RebootRequested {
		t.Fatalf("new rows must default to running: %+v", i)
	}
	return s, i
}

func setPower(ctx context.Context, s *Store, snapshot model.Instance, intent PowerIntent) error {
	return s.WithTx(ctx, func(tx *Tx) error { return tx.SetInstancePower(ctx, snapshot, intent, time.Now()) })
}

func TestSetInstancePowerIsGenerationChecked(t *testing.T) {
	ctx := context.Background()
	s, i := powerTestInstance(ctx, t)
	if err := setPower(ctx, s, i, PowerIntent{Stop: true, State: model.InstanceStopping}); err != nil {
		t.Fatal(err)
	}
	// The same decision replayed against the old generation is stale.
	if err := setPower(ctx, s, i, PowerIntent{State: model.InstancePending}); !errors.Is(err, ErrStaleSnapshot) {
		t.Fatalf("stale power request committed: %v", err)
	}
	got, err := s.GetInstance(ctx, "default", "i-a")
	if err != nil || !got.StopRequested || got.State != model.InstanceStopping || got.Generation != 2 {
		t.Fatalf("stop intent: %+v %v", got, err)
	}
	if err := s.WithTx(ctx, func(tx *Tx) error { return tx.MarkInstanceTerminating(ctx, "default", "i-a", time.Now()) }); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetInstance(ctx, "default", "i-a")
	if err != nil {
		t.Fatal(err)
	}
	if err := setPower(ctx, s, got, PowerIntent{State: model.InstancePending}); !errors.Is(err, ErrStaleSnapshot) {
		t.Fatalf("power request changed a terminating instance: %v", err)
	}
}

func TestRecordInstancePowerGuards(t *testing.T) {
	ctx := context.Background()
	s, i := powerTestInstance(ctx, t)
	if err := s.RecordInstance(ctx, i, model.InstanceStopped, "", true); err == nil {
		t.Fatal("recorded stopped without a stop request")
	}
	if err := s.RecordInstance(ctx, i, model.InstanceRunning, "", false); err == nil {
		t.Fatal("recorded running without observing it")
	}
	if err := setPower(ctx, s, i, PowerIntent{Stop: true, State: model.InstanceStopping}); err != nil {
		t.Fatal(err)
	}
	stopping, err := s.GetInstance(ctx, "default", "i-a")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordRuntimeID(ctx, "i-a", stopping.Generation, "retained"); err != nil {
		t.Fatal(err)
	}
	stopping.RuntimeID = "retained"
	if err := s.RecordInstance(ctx, stopping, model.InstanceRunning, "", true); err == nil {
		t.Fatal("recorded running while a stop is desired")
	}
	if err := s.RecordInstance(ctx, stopping, model.InstanceStopped, "", true); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetInstance(ctx, "default", "i-a")
	if err != nil || got.State != model.InstanceStopped || got.ObservedGeneration != got.Generation || got.Provisioned {
		t.Fatalf("stopped observation: %+v %v", got, err)
	}
}

func TestRecordInstanceServesReboot(t *testing.T) {
	ctx := context.Background()
	s, i := powerTestInstance(ctx, t)
	if err := s.RecordRuntimeID(ctx, "i-a", 1, "retained"); err != nil {
		t.Fatal(err)
	}
	i.RuntimeID = "retained"
	if err := s.RecordInstance(ctx, i, model.InstanceRunning, "", true); err != nil {
		t.Fatal(err)
	}
	if err := setPower(ctx, s, i, PowerIntent{Reboot: true, State: model.InstanceRunning}); err != nil {
		t.Fatal(err)
	}
	rebooting, err := s.GetInstance(ctx, "default", "i-a")
	if err != nil || !rebooting.RebootRequested {
		t.Fatalf("reboot intent: %+v %v", rebooting, err)
	}
	// A failure keeps the request so the retry reboots again.
	if err := s.RecordInstance(ctx, rebooting, model.InstanceFailed, "start failed", false); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetInstance(ctx, "default", "i-a"); !got.RebootRequested {
		t.Fatal("a failed reboot dropped the request")
	}
	if err := s.RecordInstance(ctx, rebooting, model.InstanceRunning, "", true); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetInstance(ctx, "default", "i-a"); got.RebootRequested || got.ObservedGeneration != got.Generation || got.State != model.InstanceRunning {
		t.Fatalf("served reboot not cleared: %+v", got)
	}
}
