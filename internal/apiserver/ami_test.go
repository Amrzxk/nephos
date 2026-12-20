package apiserver

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/service"
	"github.com/Amrzxk/nephos/internal/store"
	"github.com/Amrzxk/nephos/internal/version"
)

func TestAMIAPI(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	id := strings.Repeat("d", 64)
	if _, err := s.RegisterAMIs(ctx, []model.AMI{{Name: "ubuntu-24.04", Description: "Ubuntu", ImageID: id}}, model.DefaultAMIName, time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	network := service.NewNetwork(s, nil, nil)
	h := New("secret", version.Get(), func() bool { return true }, network, service.NewInstances(s, nil, nil), s, nil, WithAMIs(service.NewAMIs(s)))
	rec := apiRequest(h, http.MethodGet, "/v1/workspaces/default/amis", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"image_digest":"sha256:`+id+`"`) || !strings.Contains(rec.Body.String(), `"state":"available"`) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	ami := model.AMIIDFor(id)
	if rec := apiRequest(h, http.MethodGet, "/v1/workspaces/default/amis/"+ami, "", ""); rec.Code != http.StatusOK || readObject(t, rec)["name"] != "ubuntu-24.04" {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}
	if rec := apiRequest(h, http.MethodGet, "/v1/workspaces/default/amis/ami-00000000000000000", "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing: %d", rec.Code)
	}
	vpc, err := network.CreateVPC(ctx, service.CreateVPCInput{Name: "vpc", CIDRBlock: "10.0.0.0/16"}, "")
	if err != nil {
		t.Fatal(err)
	}
	subnet, err := network.CreateSubnet(ctx, service.CreateSubnetInput{Name: "a", VPCID: vpc.ID, CIDRBlock: "10.0.1.0/24", AvailabilityZone: "local-1a"}, "")
	if err != nil {
		t.Fatal(err)
	}
	rec = apiRequest(h, http.MethodPost, "/v1/workspaces/default/instances", `{"name":"web","subnet_id":"`+subnet.ID+`"}`, "")
	if rec.Code != http.StatusCreated || readObject(t, rec)["ami"] != ami {
		t.Fatalf("default AMI on run: %d %s", rec.Code, rec.Body.String())
	}
	rec = apiRequest(h, http.MethodPost, "/v1/workspaces/default/instances", `{"name":"x","subnet_id":"`+subnet.ID+`","ami":"windows"}`, "")
	if obj := readObject(t, rec); rec.Code != http.StatusBadRequest || obj["code"] != "InvalidAMIID.NotFound" {
		t.Fatalf("unknown AMI: %d %s", rec.Code, rec.Body.String())
	}
	if rec := apiRequest(New("secret", version.Get(), func() bool { return true }, network, nil, s, nil), http.MethodGet, "/v1/workspaces/default/amis", "", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unwired AMI service: %d", rec.Code)
	}
}
