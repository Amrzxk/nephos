package service

import (
	"context"
	"testing"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
)

func TestTerminatedInstanceStaysVisibleForAnHour(t *testing.T) {
	_, _, s, _, subnet := instanceFixture(t, "10.0.1.0/24")
	ctx := context.Background()
	clock := time.Now()
	svc := NewInstances(s, nil, func() time.Time { return clock })
	first, err := svc.Run(ctx, RunInstanceInput{Name: "web", SubnetID: subnet.ID}, "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Run(ctx, RunInstanceInput{Name: "db", SubnetID: subnet.ID}, "")
	if err != nil {
		t.Fatal(err)
	}
	terminating, err := svc.TerminateSnapshot(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	// What the reconciler does once the container and ENI are gone.
	if err := s.FinishInstanceTermination(ctx, terminating); err != nil {
		t.Fatal(err)
	}

	got, err := svc.Get(ctx, first.ID)
	if err != nil || got.State != model.InstanceTerminated || got.Name != "web" || got.InstanceType != "t3.micro" ||
		got.SubnetID != "" || got.ENI.ID != "" || got.ENI.PrivateIP.IsValid() {
		t.Fatalf("terminated snapshot: %+v %v", got, err)
	}
	page, err := svc.List(ctx, 0, "")
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("list: %+v %v", page.Items, err)
	}
	if page.Items[0].ID > page.Items[1].ID {
		t.Fatalf("list not ID-ordered: %s, %s", page.Items[0].ID, page.Items[1].ID)
	}
	// One-item pages walk live and terminated records together.
	seen := map[string]bool{}
	for token := ""; ; {
		page, err := svc.List(ctx, 1, token)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			seen[item.ID] = true
		}
		if token = page.NextPageToken; token == "" {
			break
		}
	}
	if !seen[first.ID] || !seen[second.ID] || len(seen) != 2 {
		t.Fatalf("paging missed records: %v", seen)
	}

	// AWS answers: terminate again succeeds unchanged; power actions refuse.
	again, err := svc.TerminateSnapshot(ctx, first.ID)
	if err != nil || again.State != model.InstanceTerminated {
		t.Fatalf("terminate of a terminated instance: %+v %v", again, err)
	}
	for name, change := range map[string]func(context.Context, string) (model.Instance, error){
		"stop": svc.Stop, "start": svc.Start, "reboot": svc.Reboot,
	} {
		if _, err := change(ctx, first.ID); serviceCode(t, err) != "IncorrectInstanceState" {
			t.Fatalf("%s of a terminated instance: %v", name, err)
		}
	}
	// The name and the private IP are free again.
	reused, err := svc.Run(ctx, RunInstanceInput{Name: "web", SubnetID: subnet.ID}, "")
	if err != nil || reused.ENI.PrivateIP != terminating.ENI.PrivateIP {
		t.Fatalf("name or address not released: %+v %v", reused, err)
	}

	clock = clock.Add(model.TerminatedInstanceRetention + time.Minute)
	if _, err := svc.Get(ctx, first.ID); serviceCode(t, err) != "InvalidInstanceID.NotFound" {
		t.Fatalf("expired record still visible: %v", err)
	}
	if _, err := svc.TerminateSnapshot(ctx, first.ID); serviceCode(t, err) != "InvalidInstanceID.NotFound" {
		t.Fatalf("terminate of an expired record: %v", err)
	}
	if page, err := svc.List(ctx, 0, ""); err != nil || len(page.Items) != 2 {
		t.Fatalf("expired record listed: %+v %v", page.Items, err)
	}
}
