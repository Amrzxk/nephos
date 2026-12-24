package apiserver

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Amrzxk/nephos/internal/service"
	"github.com/Amrzxk/nephos/internal/store"
	"github.com/Amrzxk/nephos/internal/version"
)

func TestKeyPairAPI(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	network := service.NewNetwork(s, nil, nil)
	ready := func() bool { return true }
	h := New("secret", version.Get(), ready, network, service.NewInstances(s, nil, nil), s, nil, WithKeyPairs(service.NewKeyPairs(s, nil)))
	const pairs = "/v1/workspaces/default/key-pairs"

	// The header would promise a replay Nephos cannot give, so it is refused
	// before anything is created.
	rec := apiRequest(h, http.MethodPost, pairs, `{"name":"me"}`, "retry-1")
	if obj := readObject(t, rec); rec.Code != http.StatusBadRequest || !strings.Contains(obj["message"].(string), "Idempotency-Key") {
		t.Fatalf("create with Idempotency-Key: %d %s", rec.Code, rec.Body.String())
	}
	rec = apiRequest(h, http.MethodPost, pairs, `{"name":"me"}`, "")
	created := readObject(t, rec)
	if rec.Code != http.StatusCreated || rec.Header().Get("Cache-Control") != "no-store" ||
		!strings.HasPrefix(created["private_key"].(string), "-----BEGIN OPENSSH PRIVATE KEY-----") {
		t.Fatalf("create: %d %v", rec.Code, rec.Header())
	}
	pair := created["key_pair"].(map[string]any)
	id := pair["id"].(string)
	if pair["key_type"] != "ed25519" || pair["name"] != "me" {
		t.Fatalf("created %v", pair)
	}
	for _, path := range []string{pairs, pairs + "/" + id} {
		rec := apiRequest(h, http.MethodGet, path, "", "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), id) || strings.Contains(strings.ToLower(rec.Body.String()), "private") {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	for _, tc := range []struct {
		name, method, path, body, code string
		status                         int
	}{
		{"duplicate", http.MethodPost, pairs, `{"name":"me"}`, "InvalidKeyPair.Duplicate", 409},
		{"import garbage", http.MethodPost, pairs + "/import", `{"name":"x","public_key":"nope"}`, "InvalidKey.Format", 400},
		{"import without a key", http.MethodPost, pairs + "/import", `{"name":"x","public_key":""}`, "InvalidParameterValue", 400},
		{"RSA creation is not offered", http.MethodPost, pairs, `{"name":"x","key_type":"rsa"}`, "InvalidParameterValue", 400},
		{"missing", http.MethodGet, pairs + "/key-00000000000000000", "", "InvalidKeyPair.NotFound", 404},
		{"delete missing", http.MethodDelete, pairs + "/key-00000000000000000", "", "InvalidKeyPair.NotFound", 404},
		{"other workspace", http.MethodGet, "/v1/workspaces/other/key-pairs", "", "InvalidWorkspace.NotFound", 404},
	} {
		rec := apiRequest(h, tc.method, tc.path, tc.body, "")
		if obj := readObject(t, rec); rec.Code != tc.status || obj["code"] != tc.code {
			t.Fatalf("%s: %d %s", tc.name, rec.Code, rec.Body.String())
		}
	}
	importBody := `{"name":"laptop","public_key":"` + pair["public_key"].(string) + `"}`
	first := apiRequest(h, http.MethodPost, pairs+"/import", importBody, "import-1")
	again := apiRequest(h, http.MethodPost, pairs+"/import", importBody, "import-1")
	if first.Code != http.StatusCreated || again.Code != http.StatusCreated || first.Body.String() != again.Body.String() {
		t.Fatalf("import replay: %d %s / %d %s", first.Code, first.Body.String(), again.Code, again.Body.String())
	}

	vpc, err := network.CreateVPC(ctx, service.CreateVPCInput{Name: "vpc", CIDRBlock: "10.0.0.0/16"}, "")
	if err != nil {
		t.Fatal(err)
	}
	subnet, err := network.CreateSubnet(ctx, service.CreateSubnetInput{Name: "a", VPCID: vpc.ID, CIDRBlock: "10.0.1.0/24", AvailabilityZone: "local-1a"}, "")
	if err != nil {
		t.Fatal(err)
	}
	rec = apiRequest(h, http.MethodPost, "/v1/workspaces/default/instances", `{"name":"web","subnet_id":"`+subnet.ID+`","key_name":"me"}`, "")
	if rec.Code != http.StatusCreated || readObject(t, rec)["key_name"] != "me" {
		t.Fatalf("run with key_name: %d %s", rec.Code, rec.Body.String())
	}
	rec = apiRequest(h, http.MethodPost, "/v1/workspaces/default/instances", `{"name":"x","subnet_id":"`+subnet.ID+`","key_name":"nobody"}`, "")
	if obj := readObject(t, rec); rec.Code != http.StatusBadRequest || obj["code"] != "InvalidKeyPair.NotFound" {
		t.Fatalf("run with an unknown key: %d %s", rec.Code, rec.Body.String())
	}
	if rec := apiRequest(h, http.MethodDelete, pairs+"/"+id, "", ""); rec.Code != http.StatusOK || readObject(t, rec)["id"] != id {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	unwired := New("secret", version.Get(), ready, network, nil, s, nil)
	if rec := apiRequest(unwired, http.MethodGet, pairs, "", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unwired key pair service: %d", rec.Code)
	}
}
