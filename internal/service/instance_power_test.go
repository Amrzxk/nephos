package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/store"
)

// observe records what the reconciler would observe for the current
// generation: a running root or a stopped instance.
func observe(t *testing.T, s *store.Store, id string, state model.InstanceState) {
	t.Helper()
	ctx := context.Background()
	current, err := s.GetInstance(ctx, "default", id)
	if err != nil {
		t.Fatal(err)
	}
	if current.RuntimeID == "" {
		runtimeID := strings.Repeat("a", 63) + string(rune('0'+current.ShortIndex%10))
		if err := s.RecordRuntimeID(ctx, id, current.Generation, runtimeID); err != nil {
			t.Fatal(err)
		}
		current.RuntimeID = runtimeID
	}
	if err := s.RecordInstance(ctx, current, state, "", true); err != nil {
		t.Fatal(err)
	}
}

func TestInstancePowerStateRules(t *testing.T) {
	svc, _, s, _, subnet := instanceFixture(t, "10.0.1.0/24")
	ctx := context.Background()
	i, err := svc.Run(ctx, RunInstanceInput{Name: "web", SubnetID: subnet.ID}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Reboot(ctx, i.ID); serviceCode(t, err) != "IncorrectInstanceState" {
		t.Fatalf("rebooting a pending instance: %v", err)
	}
	observe(t, s, i.ID, model.InstanceRunning)

	// Starting a running instance is a successful no-op, as in AWS.
	same, err := svc.Start(ctx, i.ID)
	if err != nil || same.Generation != 1 || same.State != model.InstanceRunning {
		t.Fatalf("start of running instance: %+v %v", same, err)
	}
	rebooting, err := svc.Reboot(ctx, i.ID)
	if err != nil || rebooting.State != model.InstanceRunning || !rebooting.RebootRequested || rebooting.Generation != 2 {
		t.Fatalf("reboot: %+v %v", rebooting, err)
	}
	if again, err := svc.Reboot(ctx, i.ID); err != nil || again.Generation != 2 {
		t.Fatalf("repeated reboot must not queue another: %+v %v", again, err)
	}

	stopping, err := svc.Stop(ctx, i.ID)
	if err != nil || stopping.State != model.InstanceStopping || !stopping.StopRequested || stopping.RebootRequested || stopping.Generation != 3 {
		t.Fatalf("stop: %+v %v", stopping, err)
	}
	if _, err := svc.Start(ctx, i.ID); serviceCode(t, err) != "IncorrectInstanceState" {
		t.Fatalf("starting a stopping instance: %v", err)
	}
	if _, err := svc.Reboot(ctx, i.ID); serviceCode(t, err) != "IncorrectInstanceState" {
		t.Fatalf("rebooting a stopping instance: %v", err)
	}
	if again, err := svc.Stop(ctx, i.ID); err != nil || again.Generation != 3 {
		t.Fatalf("repeated stop must be a no-op: %+v %v", again, err)
	}
	observe(t, s, i.ID, model.InstanceStopped)

	starting, err := svc.Start(ctx, i.ID)
	if err != nil || starting.State != model.InstancePending || starting.StopRequested || starting.Generation != 4 {
		t.Fatalf("start: %+v %v", starting, err)
	}

	if _, err := svc.TerminateSnapshot(ctx, i.ID); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(context.Context, string) (model.Instance, error){
		"stop": svc.Stop, "start": svc.Start, "reboot": svc.Reboot,
	} {
		if _, err := change(ctx, i.ID); serviceCode(t, err) != "IncorrectInstanceState" {
			t.Fatalf("%s of a terminating instance: %v", name, err)
		}
	}
	if _, err := svc.Stop(ctx, "i-0123456789abcdef0"); serviceCode(t, err) != "InvalidInstanceID.NotFound" {
		t.Fatalf("stop of a missing instance: %v", err)
	}
}

func TestInstancePowerEvents(t *testing.T) {
	svc, _, s, _, subnet := instanceFixture(t, "10.0.1.0/24")
	ctx := context.Background()
	i, err := svc.Run(ctx, RunInstanceInput{Name: "web", SubnetID: subnet.ID}, "")
	if err != nil {
		t.Fatal(err)
	}
	observe(t, s, i.ID, model.InstanceRunning)
	if _, err := svc.Reboot(ctx, i.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Stop(ctx, i.ID); err != nil {
		t.Fatal(err)
	}
	observe(t, s, i.ID, model.InstanceStopped)
	if _, err := svc.Start(ctx, i.ID); err != nil {
		t.Fatal(err)
	}
	events, err := s.EventsAfter(ctx, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, event := range events {
		if event.ResourceID == i.ID && event.Action != "status" {
			actions = append(actions, event.Action+":"+event.State)
		}
	}
	want := "created:pending rebooting:running stopping:stopping starting:pending"
	if got := strings.Join(actions, " "); got != want {
		t.Fatalf("events %q, want %q", got, want)
	}
}

func TestInstanceStartNeedsCapacity(t *testing.T) {
	svc, _, s, _, subnet := instanceFixture(t, "10.0.1.0/24")
	ctx := context.Background()
	svc.LimitCapacity(Capacity{InstanceMemoryBytes: 1 << 30})
	first, err := svc.Run(ctx, RunInstanceInput{Name: "first", SubnetID: subnet.ID}, "")
	if err != nil {
		t.Fatal(err)
	}
	observe(t, s, first.ID, model.InstanceRunning)
	if _, err := svc.Stop(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	// A stopping instance still holds its memory.
	if _, err := svc.Run(ctx, RunInstanceInput{Name: "second", SubnetID: subnet.ID}, ""); serviceCode(t, err) != "InsufficientInstanceCapacity" {
		t.Fatalf("launch while the only slot is stopping: %v", err)
	}
	observe(t, s, first.ID, model.InstanceStopped)
	second, err := svc.Run(ctx, RunInstanceInput{Name: "second", SubnetID: subnet.ID}, "")
	if err != nil {
		t.Fatalf("a stopped instance must free its capacity: %v", err)
	}
	if _, err := svc.Start(ctx, first.ID); serviceCode(t, err) != "InsufficientInstanceCapacity" {
		t.Fatalf("start beyond capacity: %v", err)
	}
	if got, err := svc.Get(ctx, first.ID); err != nil || got.State != model.InstanceStopped {
		t.Fatalf("refused start changed the instance: %+v %v", got, err)
	}
	if err := svc.Terminate(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	// A shutting-down instance still holds capacity until termination finishes.
	if _, err := svc.Start(ctx, first.ID); serviceCode(t, err) != "InsufficientInstanceCapacity" {
		t.Fatalf("start while the slot is shutting down: %v", err)
	}
}
