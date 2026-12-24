package imds

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
)

type fakeSource struct {
	instances map[string]model.InstanceMetadata // by VPC and address
	userData  map[string][]byte
	err       error
}

func (f *fakeSource) MetadataByAddress(_ context.Context, vpcID string, address netip.Addr) (model.InstanceMetadata, bool, error) {
	metadata, found := f.instances[vpcID+"/"+address.String()]
	return metadata, found, f.err
}

func (f *fakeSource) UserData(_ context.Context, instanceID string) ([]byte, error) {
	return f.userData[instanceID], nil
}

const (
	publicKey = "ssh-ed25519 AAAAC3Nz me"
	script    = "#!/bin/sh\nprintf 'a\x00b'\n"
)

func testMetadata(id, address string) model.InstanceMetadata {
	return model.InstanceMetadata{
		Instance: model.Instance{ID: id, InstanceType: "t3.micro", AMIID: "ami-0a1b2c3d4e5f67890", KeyName: "me", PublicKey: publicKey,
			MetadataOptions: model.DefaultMetadataOptions(),
			ENI:             model.ENI{ID: "eni-1", SubnetID: "subnet-1", PrivateIP: netip.MustParseAddr(address), MACAddress: "02:00:00:00:00:01"}},
		VPCID: "vpc-a", VPCCIDRBlock: "10.0.0.0/16", SubnetCIDRBlock: "10.0.1.0/24",
		AvailabilityZone: "local-1a", CreatedAt: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC), HasUserData: true,
	}
}

type world struct {
	*handler
	source *fakeSource
	now    time.Time
	hops   []int
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{now: time.Unix(1_800_000_000, 0), source: &fakeSource{
		instances: map[string]model.InstanceMetadata{
			"vpc-a/10.0.1.4": testMetadata("i-one", "10.0.1.4"),
			"vpc-a/10.0.1.5": testMetadata("i-two", "10.0.1.5"),
			"vpc-b/10.0.1.4": testMetadata("i-other-vpc", "10.0.1.4"),
		},
		userData: map[string][]byte{"i-one": []byte(script)},
	}}
	tokens, err := newTokens(func() time.Time { return w.now })
	if err != nil {
		t.Fatal(err)
	}
	w.handler = &handler{vpcID: "vpc-a", source: w.source, tokens: tokens,
		hopLimit: func(_ *http.Request, hops int) error { w.hops = append(w.hops, hops); return nil }}
	return w
}

func (w *world) edit(change func(*model.InstanceMetadata)) {
	metadata := w.source.instances["vpc-a/10.0.1.4"]
	change(&metadata)
	w.source.instances["vpc-a/10.0.1.4"] = metadata
}

func (w *world) do(method, path, from string, headers ...string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "http://169.254.169.254"+path, http.NoBody)
	request.RemoteAddr = from + ":40000"
	for i := 0; i < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	recorder := httptest.NewRecorder()
	w.ServeHTTP(recorder, request)
	return recorder
}

func (w *world) token(t *testing.T, from, ttl string) string {
	t.Helper()
	response := w.do(http.MethodPut, tokenPath, from, tokenTTLHeader, ttl)
	if response.Code != http.StatusOK || response.Header().Get(tokenTTLHeader) != ttl || response.Body.Len() == 0 {
		t.Fatalf("token request: %d %v %q", response.Code, response.Header(), response.Body)
	}
	return response.Body.String()
}

func TestMetadataPaths(t *testing.T) {
	const name = "ip-10-0-1-4.local-1.compute.internal"
	w := newWorld(t)
	for path, want := range map[string]string{
		"/latest/":                                                     "dynamic\nmeta-data\nuser-data",
		"/latest/meta-data/":                                           "ami-id\nhostname\ninstance-id\ninstance-type\nlocal-hostname\nlocal-ipv4\nmac\nnetwork/\nplacement/\npublic-keys/",
		"/latest/meta-data":                                            "ami-id\nhostname\ninstance-id\ninstance-type\nlocal-hostname\nlocal-ipv4\nmac\nnetwork/\nplacement/\npublic-keys/",
		"/latest/meta-data/ami-id":                                     "ami-0a1b2c3d4e5f67890",
		"/latest/meta-data/hostname":                                   name,
		"/latest/meta-data/mac":                                        "02:00:00:00:00:01",
		"/latest/meta-data/placement":                                  "availability-zone\nregion",
		"/latest/meta-data/placement/availability-zone":                "local-1a",
		"/latest/meta-data/placement/region":                           "local-1",
		"/latest/meta-data/public-keys/":                               "0=me",
		"/latest/meta-data/network/interfaces/macs/":                   "02:00:00:00:00:01/",
		"/latest/meta-data/network/interfaces/macs/02:00:00:00:00:01/": "device-number\ninterface-id\nlocal-hostname\nlocal-ipv4s\nmac\nowner-id\nsubnet-id\nsubnet-ipv4-cidr-block\nvpc-id\nvpc-ipv4-cidr-block\nvpc-ipv4-cidr-blocks",
		"/latest/meta-data/network/interfaces/macs/02:00:00:00:00:01/device-number":          "0",
		"/latest/meta-data/network/interfaces/macs/02:00:00:00:00:01/interface-id":           "eni-1",
		"/latest/meta-data/network/interfaces/macs/02:00:00:00:00:01/subnet-id":              "subnet-1",
		"/latest/meta-data/network/interfaces/macs/02:00:00:00:00:01/subnet-ipv4-cidr-block": "10.0.1.0/24",
		"/latest/meta-data/network/interfaces/macs/02:00:00:00:00:01/vpc-id":                 "vpc-a",
		"/latest/meta-data/network/interfaces/macs/02:00:00:00:00:01/vpc-ipv4-cidr-block":    "10.0.0.0/16",
		"/latest/meta-data/public-keys/0/":                                                   "openssh-key",
		"/latest/meta-data/public-keys/0/openssh-key":                                        publicKey,
		"/latest/dynamic/":                   "instance-identity/",
		"/latest/dynamic/instance-identity/": "document",
		"/latest/user-data":                  script,
		// cloud-init asks for dated versions, never for latest (SP4 finding 1).
		"/2009-04-04/meta-data/instance-id":    "i-one",
		"/2021-03-23/meta-data/instance-type":  "t3.micro",
		"/2018-09-24/meta-data/local-ipv4":     "10.0.1.4",
		"/2016-09-02/meta-data/local-hostname": name,
		"/2009-04-04/user-data":                script,
	} {
		if response := w.do(http.MethodGet, path, "10.0.1.4"); response.Code != http.StatusOK || response.Body.String() != want {
			t.Errorf("GET %s = %d %q, want %q", path, response.Code, response.Body, want)
		}
	}
	index := strings.Split(w.do(http.MethodGet, "/", "10.0.1.4").Body.String(), "\n")
	if index[len(index)-1] != "latest" || !strings.Contains(strings.Join(index, " "), "2009-04-04") {
		t.Errorf("version index = %v", index)
	}
	for _, path := range []string{
		"/meta-data/instance-id", "/2009-04-05/meta-data/", "/latest/meta-data/nope", "/latest/meta-data/instance-id/",
		"/latest/meta-data/iam/", "/latest/meta-data/iam/security-credentials/", "/latest/meta-data/security-groups", "/latest/meta", "/latest//",
	} {
		if response := w.do(http.MethodGet, path, "10.0.1.4"); response.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d %q, want 404", path, response.Code, response.Body)
		}
	}
	if response := w.do(http.MethodPost, "/latest/meta-data/", "10.0.1.4"); response.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d", response.Code)
	}
}

func TestIdentityDocument(t *testing.T) {
	w := newWorld(t)
	var document map[string]any
	if err := json.Unmarshal(w.do(http.MethodGet, "/latest/dynamic/instance-identity/document", "10.0.1.4").Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{"instanceId": "i-one", "imageId": "ami-0a1b2c3d4e5f67890", "region": "local-1",
		"availabilityZone": "local-1a", "privateIp": "10.0.1.4", "accountId": "000000000000", "pendingTime": "2026-12-24T10:00:00Z"} {
		if document[key] != want {
			t.Errorf("%s = %v, want %v", key, document[key], want)
		}
	}
}

// What an instance launched without must be absent, not empty: cloud-init
// treats an empty value as data.
func TestAbsentMetadata(t *testing.T) {
	w := newWorld(t)
	w.edit(func(m *model.InstanceMetadata) {
		m.HasUserData = false
		m.Instance.KeyName, m.Instance.PublicKey, m.Instance.AMIID = "", "", ""
	})
	for _, path := range []string{"/latest/user-data", "/latest/meta-data/public-keys/", "/latest/meta-data/public-keys/0/openssh-key", "/latest/meta-data/ami-id"} {
		if response := w.do(http.MethodGet, path, "10.0.1.4"); response.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d %q, want 404", path, response.Code, response.Body)
		}
	}
	if got := w.do(http.MethodGet, "/latest/", "10.0.1.4").Body.String(); got != "dynamic\nmeta-data" {
		t.Errorf("version listing = %q", got)
	}
	if got := w.do(http.MethodGet, "/latest/meta-data/", "10.0.1.4").Body.String(); strings.Contains(got, "public-keys") || strings.Contains(got, "ami-id") {
		t.Errorf("listing names absent entries: %q", got)
	}
}

func TestCallerIsItsSourceAddress(t *testing.T) {
	w := newWorld(t)
	forged := []string{"X-Forwarded-For", "10.0.1.4", "Host", "10.0.1.4"}
	if got := w.do(http.MethodGet, "/latest/meta-data/instance-id", "10.0.1.5", forged...).Body.String(); got != "i-two" {
		t.Errorf("10.0.1.5 is %q", got)
	}
	if response := w.do(http.MethodGet, "/latest/meta-data/instance-id", "10.0.1.9"); response.Code != http.StatusNotFound {
		t.Errorf("unknown caller got %d", response.Code)
	}
	w.vpcID = "vpc-b"
	if got := w.do(http.MethodGet, "/latest/meta-data/instance-id", "10.0.1.4").Body.String(); got != "i-other-vpc" {
		t.Errorf("the same address in another VPC is %q", got)
	}
}

func TestTokens(t *testing.T) {
	const path = "/latest/meta-data/instance-id"
	w := newWorld(t)
	token := w.token(t, "10.0.1.4", "60")
	get := func(from, token string) int {
		return w.do(http.MethodGet, path, from, tokenHeader, token).Code
	}
	for _, mode := range []string{model.MetadataTokensOptional, model.MetadataTokensRequired} {
		w.edit(func(m *model.InstanceMetadata) { m.Instance.MetadataOptions.HTTPTokens = mode })
		wantV1 := http.StatusOK
		if mode == model.MetadataTokensRequired {
			wantV1 = http.StatusUnauthorized
		}
		for _, v1 := range []string{path, "/", "/latest/user-data"} {
			if got := w.do(http.MethodGet, v1, "10.0.1.4").Code; got != wantV1 {
				t.Errorf("%s: IMDSv1 GET %s = %d, want %d", mode, v1, got, wantV1)
			}
		}
		if got := get("10.0.1.4", token); got != http.StatusOK {
			t.Errorf("%s: valid token = %d", mode, got)
		}
		tampered := "A" + token[1:]
		if tampered == token {
			tampered = "B" + token[1:]
		}
		for name, bad := range map[string]string{"garbage": "x", "tampered": tampered, "truncated": token[:len(token)-4]} {
			if got := get("10.0.1.4", bad); got != http.StatusUnauthorized {
				t.Errorf("%s: %s token = %d", mode, name, got)
			}
		}
	}
	if got := get("10.0.1.5", token); got != http.StatusUnauthorized {
		t.Errorf("another instance's token = %d", got)
	}
	w.now = w.now.Add(59 * time.Second)
	if got := get("10.0.1.4", token); got != http.StatusOK {
		t.Errorf("token before its expiry = %d", got)
	}
	w.now = w.now.Add(time.Second)
	if got := get("10.0.1.4", token); got != http.StatusUnauthorized {
		t.Errorf("expired token = %d", got)
	}
	restarted, err := newTokens(func() time.Time { return w.now })
	if err != nil {
		t.Fatal(err)
	}
	token = w.token(t, "10.0.1.4", "21600")
	w.tokens = restarted
	if got := get("10.0.1.4", token); got != http.StatusUnauthorized {
		t.Errorf("token after a daemon restart = %d", got)
	}
}

func TestTokenRequests(t *testing.T) {
	w := newWorld(t)
	for _, tc := range []struct {
		name    string
		method  string
		headers []string
		want    int
	}{
		{"no TTL", http.MethodPut, nil, 400},
		{"zero TTL", http.MethodPut, []string{tokenTTLHeader, "0"}, 400},
		{"TTL above six hours", http.MethodPut, []string{tokenTTLHeader, "21601"}, 400},
		{"TTL not a number", http.MethodPut, []string{tokenTTLHeader, "1h"}, 400},
		{"through a proxy", http.MethodPut, []string{tokenTTLHeader, "60", "X-Forwarded-For", "10.0.1.4"}, 403},
		{"GET", http.MethodGet, []string{tokenTTLHeader, "60"}, 405},
	} {
		if response := w.do(tc.method, tokenPath, "10.0.1.4", tc.headers...); response.Code != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, response.Code, tc.want)
		}
	}
	if len(w.hops) != 0 {
		t.Errorf("refused requests changed the hop limit: %v", w.hops)
	}
	w.edit(func(m *model.InstanceMetadata) { m.Instance.MetadataOptions.HTTPPutResponseHopLimit = 3 })
	w.token(t, "10.0.1.4", "60")
	if len(w.hops) != 1 || w.hops[0] != 3 {
		t.Errorf("hop limits set = %v, want [3]", w.hops)
	}
	// A token that could travel too far must not be sent at all.
	w.hopLimit = func(*http.Request, int) error { return errors.New("no socket") }
	if response := w.do(http.MethodPut, tokenPath, "10.0.1.4", tokenTTLHeader, "60"); response.Code != http.StatusServiceUnavailable || len(response.Body.String()) > 40 {
		t.Errorf("token without a hop limit = %d %q", response.Code, response.Body)
	}
}

func TestDisabledAndFailing(t *testing.T) {
	w := newWorld(t)
	w.edit(func(m *model.InstanceMetadata) { m.Instance.MetadataOptions.HTTPEndpoint = model.MetadataDisabled })
	for method, path := range map[string]string{http.MethodGet: "/latest/meta-data/", http.MethodPut: tokenPath} {
		if response := w.do(method, path, "10.0.1.4", tokenTTLHeader, "60"); response.Code != http.StatusForbidden {
			t.Errorf("disabled endpoint: %s %s = %d, want 403", method, path, response.Code)
		}
	}
	w.source.err = errors.New("database is locked")
	response := w.do(http.MethodGet, "/latest/meta-data/", "10.0.1.5")
	if response.Code != http.StatusServiceUnavailable || strings.Contains(response.Body.String(), "database") {
		t.Errorf("failing store = %d %q", response.Code, response.Body)
	}
}
