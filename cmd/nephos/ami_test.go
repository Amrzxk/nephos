package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Amrzxk/nephos/pkg/client"
)

func TestAMICLI(t *testing.T) {
	var runBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/workspaces/default/amis":
			fmt.Fprint(w, `{"items":[
				{"id":"ami-00000000000000001","name":"ubuntu-24.04","description":"old","state":"available","image_digest":"sha256:1","created_at":"2026-12-01T00:00:00Z"},
				{"id":"ami-00000000000000002","name":"ubuntu-24.04","description":"new","state":"available","image_digest":"sha256:2","created_at":"2026-12-20T00:00:00Z"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/workspaces/default/instances":
			raw, _ := io.ReadAll(r.Body)
			runBody = string(raw)
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{"id":"i-00000000000000001","name":"web","state":"pending","ami":"ami-00000000000000002"}`)
		case strings.HasPrefix(r.URL.Path, "/v1/workspaces/default/subnets/"):
			fmt.Fprint(w, `{"id":"subnet-00000000000000001","name":"a"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"code":"InvalidAMIID.NotFound","message":"missing"}`)
		}
	}))
	defer srv.Close()
	cfg := resourceConfig{endpoint: srv.URL, credentialPath: tokenFile(t, testToken()), pollInterval: time.Millisecond}
	ctx := context.Background()
	code, out, errOut := runCLIWithAPI(ctx, t, cfg, "ami", "list")
	if code != 0 || !strings.Contains(out, "ami-00000000000000001\tubuntu-24.04\tavailable\told\n") {
		t.Fatalf("list: code=%d out=%q err=%q", code, out, errOut)
	}
	// A name selects the newest build, as run --ami does.
	code, out, errOut = runCLIWithAPI(ctx, t, cfg, "ami", "describe", "ubuntu-24.04", "-o", "json")
	var ami client.Ami
	if code != 0 || json.Unmarshal([]byte(out), &ami) != nil || ami.Id != "ami-00000000000000002" {
		t.Fatalf("describe by name: code=%d out=%q err=%q", code, out, errOut)
	}
	if code, _, errOut = runCLIWithAPI(ctx, t, cfg, "ami", "describe", "windows"); code == 0 || !strings.Contains(errOut, "not found") {
		t.Fatalf("unknown name: code=%d err=%q", code, errOut)
	}
	if code, _, _ = runCLIWithAPI(ctx, t, cfg, "ami", "delete", "x"); code != exitUsage {
		t.Fatalf("AMIs are read-only: code=%d", code)
	}
	code, _, errOut = runCLIWithAPI(ctx, t, cfg, "instance", "run", "web", "--subnet", "subnet-00000000000000001", "--ami", "ubuntu-24.04")
	if code != 0 || !strings.Contains(runBody, `"ami":"ubuntu-24.04"`) {
		t.Fatalf("run --ami: code=%d body=%q err=%q", code, runBody, errOut)
	}
}
