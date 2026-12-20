package apiserver

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Amrzxk/nephos/internal/compute"
	"github.com/Amrzxk/nephos/internal/service"
	"github.com/Amrzxk/nephos/internal/store"
	"github.com/Amrzxk/nephos/internal/version"
)

type fakeConsoleOutput struct {
	output    []byte
	lookupErr error
	readErr   error
	limit     int
}

func (f *fakeConsoleOutput) Lookup(_ context.Context, identity compute.Identity) (compute.Reference, error) {
	return compute.Reference{Identity: identity, ID: compute.RuntimeID(strings.Repeat("a", 64))}, f.lookupErr
}

func (f *fakeConsoleOutput) ConsoleOutput(_ context.Context, _ compute.Reference, limit int) ([]byte, error) {
	f.limit = limit
	return f.output, f.readErr
}

func TestConsoleOutputAPI(t *testing.T) {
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
	i, err := instances.Run(ctx, service.RunInstanceInput{Name: "web", SubnetID: subnet.ID}, "")
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/workspaces/default/instances/" + i.ID + "/console-output"

	// "é" is two bytes; the 64 KiB cut can leave its second byte first.
	source := &fakeConsoleOutput{output: []byte("\xa9 boot\r\nWelcome \xff\r\n")}
	h := New("secret", version.Get(), func() bool { return true }, network, instances, s, nil, WithConsoleOutput(source))
	rec := apiRequest(h, http.MethodGet, path, "", "")
	obj := readObject(t, rec)
	if rec.Code != http.StatusOK || obj["instance_id"] != i.ID || obj["output"] != " boot\r\nWelcome \uFFFD\r\n" || obj["timestamp"] == "" {
		t.Fatalf("console output: %d %s", rec.Code, rec.Body.String())
	}
	if source.limit != 64<<10 {
		t.Fatalf("read limit %d, want EC2's 64 KiB", source.limit)
	}

	source.lookupErr = compute.ErrNotFound
	if rec := apiRequest(h, http.MethodGet, path, "", ""); rec.Code != http.StatusOK || readObject(t, rec)["output"] != "" {
		t.Fatalf("instance without a root yet: %d %s", rec.Code, rec.Body.String())
	}
	source.lookupErr, source.readErr = nil, errors.New("podman socket closed")
	if rec := apiRequest(h, http.MethodGet, path, "", ""); rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "socket") {
		t.Fatalf("read failure: %d %s", rec.Code, rec.Body.String())
	}

	terminating, err := instances.TerminateSnapshot(ctx, i.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishInstanceTermination(ctx, terminating); err != nil {
		t.Fatal(err)
	}
	rec = apiRequest(h, http.MethodGet, path, "", "")
	if rec.Code != http.StatusConflict || readObject(t, rec)["code"] != "IncorrectInstanceState" {
		t.Fatalf("terminated instance: %d %s", rec.Code, rec.Body.String())
	}
	// The terminated record itself has no network fields.
	rec = apiRequest(h, http.MethodGet, "/v1/workspaces/default/instances/"+i.ID, "", "")
	obj = readObject(t, rec)
	if rec.Code != http.StatusOK || obj["state"] != "terminated" || obj["private_ip"] != nil || obj["subnet_id"] != nil || obj["eni_id"] != nil {
		t.Fatalf("terminated instance: %d %s", rec.Code, rec.Body.String())
	}

	without := New("secret", version.Get(), func() bool { return true }, network, instances, s, nil)
	if rec := apiRequest(without, http.MethodGet, path, "", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no console source: %d", rec.Code)
	}
}
