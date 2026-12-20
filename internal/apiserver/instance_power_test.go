package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/service"
	"github.com/Amrzxk/nephos/internal/store"
	"github.com/Amrzxk/nephos/internal/version"
)

func TestInstancePowerAPI(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	network := service.NewNetwork(s, nil, nil)
	vpc, err := network.CreateVPC(ctx, service.CreateVPCInput{Name: "vpc", CIDRBlock: "10.0.0.0/16"}, "")
	if err != nil {
		t.Fatal(err)
	}
	subnet, err := network.CreateSubnet(ctx, service.CreateSubnetInput{Name: "subnet", VPCID: vpc.ID, CIDRBlock: "10.0.1.0/24", AvailabilityZone: "local-1a"}, "")
	if err != nil {
		t.Fatal(err)
	}
	instances := service.NewInstances(s, nil, nil)
	h := New("secret", version.Get(), func() bool { return true }, network, instances, s, nil)
	i, err := instances.Run(ctx, service.RunInstanceInput{Name: "web", SubnetID: subnet.ID}, "")
	if err != nil {
		t.Fatal(err)
	}
	base := "/v1/workspaces/default/instances/" + i.ID
	expect := func(action string, status int, field, want string) {
		t.Helper()
		rec := apiRequest(h, http.MethodPost, base+"/"+action, "", "")
		if rec.Code != status {
			t.Fatalf("%s: status %d, want %d: %s", action, rec.Code, status, rec.Body.String())
		}
		if got := readObject(t, rec)[field]; got != want {
			t.Fatalf("%s: %s=%v, want %s", action, field, got, want)
		}
	}
	expect("reboot", http.StatusConflict, "code", "IncorrectInstanceState")
	expect("stop", http.StatusAccepted, "state", "stopping")
	expect("start", http.StatusConflict, "code", "IncorrectInstanceState")
	current, err := s.GetInstance(ctx, "default", i.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordInstance(ctx, current, model.InstanceStopped, "", true); err != nil {
		t.Fatal(err)
	}
	expect("start", http.StatusAccepted, "state", "pending")
	if rec := apiRequest(h, http.MethodPost, "/v1/workspaces/default/instances/i-0123456789abcdef0/stop", "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("stop of a missing instance: %d %s", rec.Code, rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, base+"/stop", http.NoBody)
	req.Host = "localhost:7788"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated stop: %d", rec.Code)
	}
}
