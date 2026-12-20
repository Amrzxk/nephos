package reconcile

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Amrzxk/nephos/internal/compute"
	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/service"
	"github.com/Amrzxk/nephos/internal/store"
)

// powerWorld is one running instance with its reconciler and fake runtime.
type powerWorld struct {
	ctx      context.Context
	store    *store.Store
	svc      *service.Instances
	ctrl     *InstanceController
	runtime  *instanceTestRuntime
	instance model.Instance
}

func runningTestInstance(t *testing.T) powerWorld {
	t.Helper()
	ctx, s, subnet := instanceTestWorld(t)
	i := testRunInstance(ctx, t, s, subnet, "web", "")
	runtime := &instanceTestRuntime{}
	c := NewInstances(s, &instanceTestNetwork{ready: true}, runtime, time.Minute)
	if err := c.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	return powerWorld{ctx: ctx, store: s, svc: service.NewInstances(s, nil, nil), ctrl: c, runtime: runtime, instance: i}
}

func mustInstance(ctx context.Context, t *testing.T, s *store.Store, id string) model.Instance {
	t.Helper()
	got, err := s.GetInstance(ctx, "default", id)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestInstanceStopStartKeepsRootAndENI(t *testing.T) {
	w := runningTestInstance(t)
	ctx, s, svc, c, runtime, i := w.ctx, w.store, w.svc, w.ctrl, w.runtime, w.instance
	before := mustInstance(ctx, t, s, i.ID)
	if _, err := svc.Stop(ctx, i.ID); err != nil {
		t.Fatal(err)
	}
	if got := mustInstance(ctx, t, s, i.ID); got.State != model.InstanceStopping {
		t.Fatalf("stop did not commit stopping: %+v", got)
	}
	if err := c.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	stopped := mustInstance(ctx, t, s, i.ID)
	if stopped.State != model.InstanceStopped || stopped.ObservedGeneration != stopped.Generation || runtime.stops != 1 || runtime.deletes != 0 {
		t.Fatalf("stop did not converge cleanly: %+v stops=%d deletes=%d", stopped, runtime.stops, runtime.deletes)
	}
	// A periodic resync of a stopped instance changes nothing and starts nothing.
	if err := c.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if again := mustInstance(ctx, t, s, i.ID); again.State != model.InstanceStopped || runtime.starts != 1 {
		t.Fatalf("resync disturbed a stopped instance: %+v starts=%d", again, runtime.starts)
	}
	if _, err := svc.Start(ctx, i.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	started := mustInstance(ctx, t, s, i.ID)
	if started.State != model.InstanceRunning || started.ObservedGeneration != started.Generation || runtime.creates != 1 || runtime.starts != 2 {
		t.Fatalf("start did not reuse the root: %+v creates=%d starts=%d", started, runtime.creates, runtime.starts)
	}
	if started.ENI.ID != before.ENI.ID || started.ENI.PrivateIP != before.ENI.PrivateIP || started.ENI.MACAddress != before.ENI.MACAddress || started.RuntimeID != before.RuntimeID {
		t.Fatalf("stop/start changed identity: before %+v after %+v", before, started)
	}
}

func TestInstanceRebootStopsThenStartsAndStaysRunning(t *testing.T) {
	w := runningTestInstance(t)
	ctx, s, svc, c, runtime, i := w.ctx, w.store, w.svc, w.ctrl, w.runtime, w.instance
	requested, err := svc.Reboot(ctx, i.ID)
	if err != nil {
		t.Fatal(err)
	}
	if requested.State != model.InstanceRunning || !requested.RebootRequested {
		t.Fatalf("reboot request snapshot: %+v", requested)
	}
	if err := c.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	got := mustInstance(ctx, t, s, i.ID)
	if got.State != model.InstanceRunning || got.RebootRequested || got.ObservedGeneration != got.Generation || runtime.stops != 1 || runtime.starts != 2 || runtime.creates != 1 {
		t.Fatalf("reboot did not converge: %+v stops=%d starts=%d creates=%d", got, runtime.stops, runtime.starts, runtime.creates)
	}
	// The served request is cleared: a resync does not reboot again.
	if err := c.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if runtime.stops != 1 || runtime.starts != 2 {
		t.Fatalf("resync repeated the reboot: stops=%d starts=%d", runtime.stops, runtime.starts)
	}
}

func TestInstanceStopBeforeCreateKeepsNothing(t *testing.T) {
	ctx, s, subnet := instanceTestWorld(t)
	i := testRunInstance(ctx, t, s, subnet, "early", "")
	svc := service.NewInstances(s, nil, nil)
	if _, err := svc.Stop(ctx, i.ID); err != nil {
		t.Fatal(err)
	}
	runtime := &instanceTestRuntime{}
	c := NewInstances(s, &instanceTestNetwork{ready: true}, runtime, time.Minute)
	if err := c.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	got := mustInstance(ctx, t, s, i.ID)
	if got.State != model.InstanceStopped || got.Provisioned || runtime.creates != 0 || runtime.stops != 0 {
		t.Fatalf("stopping a never-created instance: %+v creates=%d stops=%d", got, runtime.creates, runtime.stops)
	}
	// Starting it later creates the root for the first time.
	if _, err := svc.Start(ctx, i.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if got := mustInstance(ctx, t, s, i.ID); got.State != model.InstanceRunning || runtime.creates != 1 {
		t.Fatalf("first start after stop: %+v creates=%d", got, runtime.creates)
	}
}

func TestInstanceStopFailsWhenProvisionedRootIsMissing(t *testing.T) {
	w := runningTestInstance(t)
	ctx, s, svc, c, runtime, i := w.ctx, w.store, w.svc, w.ctrl, w.runtime, w.instance
	runtime.mu.Lock()
	clear(runtime.references)
	runtime.mu.Unlock()
	if _, err := svc.Stop(ctx, i.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if got := mustInstance(ctx, t, s, i.ID); got.State != model.InstanceFailed {
		t.Fatalf("missing retained root was reported as stopped: %+v", got)
	}
}

func TestInstanceTerminateStoppedInstance(t *testing.T) {
	w := runningTestInstance(t)
	ctx, s, svc, c, runtime, i := w.ctx, w.store, w.svc, w.ctrl, w.runtime, w.instance
	if _, err := svc.Stop(ctx, i.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svc.Terminate(ctx, i.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetInstance(ctx, "default", i.ID); err == nil || runtime.deletes != 1 {
		t.Fatalf("stopped instance was not terminated: err=%v deletes=%d", err, runtime.deletes)
	}
}

func TestUndiagnosedStartRetryKeepsTheHookReason(t *testing.T) {
	ctx, s, subnet := instanceTestWorld(t)
	i := testRunInstance(ctx, t, s, subnet, "hook", "")
	runtime := &instanceTestRuntime{startErr: errors.New("crun: error executing hook `/usr/local/bin/nephos-hook` (exit code: 1)")}
	c := NewInstances(s, &instanceTestNetwork{ready: true}, runtime, time.Minute)
	if err := c.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	runtime.mu.Lock()
	runtime.startErr = errors.Join(errors.New("container create failed (no logs from conmon)"), compute.ErrStartUndiagnosed)
	runtime.mu.Unlock()
	if err := c.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	got := mustInstance(ctx, t, s, i.ID)
	if got.State != model.InstanceFailed || !strings.Contains(got.StateReason, "error executing hook") || runtime.starts != 2 {
		t.Fatalf("undiagnosed retry replaced the hook reason: %+v starts=%d", got, runtime.starts)
	}
}

func TestUndiagnosedFirstFailureIsStillReported(t *testing.T) {
	ctx, s, subnet := instanceTestWorld(t)
	i := testRunInstance(ctx, t, s, subnet, "hook", "")
	runtime := &instanceTestRuntime{startErr: errors.Join(errors.New("container create failed (no logs from conmon)"), compute.ErrStartUndiagnosed)}
	c := NewInstances(s, &instanceTestNetwork{ready: true}, runtime, time.Minute)
	if err := c.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if got := mustInstance(ctx, t, s, i.ID); got.State != model.InstanceFailed || !strings.Contains(got.StateReason, "no logs from conmon") {
		t.Fatalf("first undiagnosed failure hidden: %+v", got)
	}
}
