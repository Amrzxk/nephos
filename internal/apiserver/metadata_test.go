package apiserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Amrzxk/nephos/internal/service"
	"github.com/Amrzxk/nephos/internal/store"
	"github.com/Amrzxk/nephos/internal/version"
)

func TestInstanceMetadataAPI(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	network := service.NewNetwork(s, nil, nil)
	h := New("secret", version.Get(), func() bool { return true }, network, service.NewInstances(s, nil, nil), s, nil)
	vpc, err := network.CreateVPC(ctx, service.CreateVPCInput{Name: "vpc", CIDRBlock: "10.0.0.0/16"}, "")
	if err != nil {
		t.Fatal(err)
	}
	subnet, err := network.CreateSubnet(ctx, service.CreateSubnetInput{Name: "a", VPCID: vpc.ID, CIDRBlock: "10.0.1.0/24", AvailabilityZone: "local-1a"}, "")
	if err != nil {
		t.Fatal(err)
	}
	const instances = "/v1/workspaces/default/instances"
	body := func(name, fields string) string {
		return `{"name":"` + name + `","subnet_id":"` + subnet.ID + `"` + fields + `}`
	}

	for name, tc := range map[string]struct{ fields, code string }{
		"both kinds of user data": {`,"user_data":"a","user_data_base64":"YQ=="`, "InvalidParameterCombination"},
		"broken base64":           {`,"user_data_base64":"%%"`, "InvalidUserData.Malformed"},
		"large user data":         {`,"user_data":"` + strings.Repeat("a", 16385) + `"`, "InvalidParameterValue"},
		"hop limit 0":             {`,"metadata_options":{"http_put_response_hop_limit":0}`, "InvalidParameterValue"},
		"hop limit 65":            {`,"metadata_options":{"http_put_response_hop_limit":65}`, "InvalidParameterValue"},
		"unknown tokens value":    {`,"metadata_options":{"http_tokens":"v2"}`, "InvalidParameterValue"},
	} {
		rec := apiRequest(h, http.MethodPost, instances, body("bad", tc.fields), "")
		if obj := readObject(t, rec); rec.Code != http.StatusBadRequest || obj["code"] != tc.code {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}

	const secret = "user-data-secret"
	binary := []byte("\x1f\x8b\x00\xff" + secret)
	encoded := base64.StdEncoding.EncodeToString(binary)
	request := body("web", `,"user_data_base64":"`+encoded+`","metadata_options":{"http_tokens":"required","http_put_response_hop_limit":2}`)
	first := apiRequest(h, http.MethodPost, instances, request, "run-1")
	created := readObject(t, first)
	options, _ := created["metadata_options"].(map[string]any)
	if first.Code != http.StatusCreated || options["http_endpoint"] != "enabled" || options["http_tokens"] != "required" || options["http_put_response_hop_limit"] != float64(2) {
		t.Fatalf("run: %d %s", first.Code, first.Body.String())
	}
	id := created["id"].(string)
	if data, err := s.UserData(ctx, id); err != nil || !bytes.Equal(data, binary) {
		t.Fatalf("stored user data = %q, %v", data, err)
	}
	again := apiRequest(h, http.MethodPost, instances, request, "run-1")
	if again.Code != http.StatusCreated || again.Body.String() != first.Body.String() {
		t.Fatalf("replay: %d %s", again.Code, again.Body.String())
	}
	// User data may hold secrets, so no response returns it.
	for _, rec := range []string{first.Body.String(), apiRequest(h, http.MethodGet, instances, "", "").Body.String(), apiRequest(h, http.MethodGet, instances+"/"+id, "", "").Body.String()} {
		if strings.Contains(rec, "user_data") || strings.Contains(rec, secret) || strings.Contains(rec, encoded) {
			t.Fatalf("a response holds user data: %s", rec)
		}
	}

	text := apiRequest(h, http.MethodPost, instances, body("text", `,"user_data":"#!/bin/sh\n"`), "")
	created = readObject(t, text)
	options, _ = created["metadata_options"].(map[string]any)
	if text.Code != http.StatusCreated || options["http_tokens"] != "optional" || options["http_put_response_hop_limit"] != float64(1) {
		t.Fatalf("defaults: %d %s", text.Code, text.Body.String())
	}
	if data, err := s.UserData(ctx, created["id"].(string)); err != nil || string(data) != "#!/bin/sh\n" {
		t.Fatalf("stored text = %q, %v", data, err)
	}

	if rec := apiRequest(h, http.MethodDelete, instances+"/"+id, "", ""); rec.Code >= 300 {
		t.Fatalf("terminate: %d %s", rec.Code, rec.Body.String())
	}
	current, err := s.GetInstance(ctx, "default", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishInstanceTermination(ctx, current); err != nil {
		t.Fatal(err)
	}
	if got := readObject(t, apiRequest(h, http.MethodGet, instances+"/"+id, "", "")); got["state"] != "terminated" || got["metadata_options"] != nil {
		t.Fatalf("terminated instance: %v", got)
	}
}
