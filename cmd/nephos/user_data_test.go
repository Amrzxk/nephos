package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// runInstanceRequest returns what the CLI sent to the API, or nil if it sent nothing.
func runInstanceRequest(t *testing.T, args ...string) (code int, request map[string]any, errOut string) {
	t.Helper()
	token := testToken()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &request)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id":"i-00000000000000001","name":"web","state":"pending"}`)
			return
		}
		_, _ = io.WriteString(w, `{"items":[{"id":"subnet-00000000000000001","name":"a","vpc_id":"vpc-00000000000000001"}]}`)
	}))
	t.Cleanup(server.Close)
	cfg := resourceConfig{endpoint: server.URL, credentialPath: tokenFile(t, token), pollInterval: time.Millisecond}
	code, _, errOut = runCLIWithAPI(context.Background(), t, cfg, append([]string{"instance", "run", "web", "--subnet", "subnet-00000000000000001"}, args...)...)
	return code, request, errOut
}

func TestRunSendsUserDataUnchanged(t *testing.T) {
	file := filepath.Join(t.TempDir(), "data")
	write := func(data string) string {
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		return "file://" + filepath.ToSlash(file)
	}
	for name, tc := range map[string]struct {
		argument, want string
		warns          bool
	}{
		"text":            {"#!/bin/sh\necho hi", "#!/bin/sh\necho hi", false},
		"binary file":     {"", "\x1f\x8b\x00\xff\r\n", false},
		"windows script":  {"", "#!/bin/sh\r\necho hi\r\n", true},
		"full size":       {"", strings.Repeat("a", maxUserDataBytes), false},
		"windows, no bin": {"", "#cloud-config\r\n", false},
	} {
		argument := tc.argument
		if argument == "" {
			argument = write(tc.want)
		}
		code, request, errOut := runInstanceRequest(t, "--user-data", argument)
		encoded, _ := request["user_data_base64"].(string)
		data, err := base64.StdEncoding.DecodeString(encoded)
		if code != 0 || err != nil || string(data) != tc.want || request["user_data"] != nil {
			t.Errorf("%s: code=%d sent %.60q, %v, stderr %q", name, code, data, err, errOut)
		}
		if strings.Contains(errOut, "CRLF") != tc.warns {
			t.Errorf("%s: stderr %q", name, errOut)
		}
	}
	for name, argument := range map[string]string{"too large": write(strings.Repeat("a", maxUserDataBytes+1)), "missing file": "file:///does/not/exist"} {
		if code, request, errOut := runInstanceRequest(t, "--user-data", argument); code == 0 || request != nil || !strings.Contains(errOut, "--user-data") {
			t.Errorf("%s: code=%d request=%v stderr=%q", name, code, request, errOut)
		}
	}
}

func TestRunMetadataFlags(t *testing.T) {
	if code, request, errOut := runInstanceRequest(t); code != 0 || request["metadata_options"] != nil || request["user_data_base64"] != nil {
		t.Fatalf("defaults: code=%d request=%v stderr=%q", code, request, errOut)
	}
	code, request, errOut := runInstanceRequest(t, "--http-endpoint", "disabled", "--http-tokens", "required", "--http-put-response-hop-limit", "2")
	options, _ := request["metadata_options"].(map[string]any)
	if code != 0 || options["http_endpoint"] != "disabled" || options["http_tokens"] != "required" || options["http_put_response_hop_limit"] != float64(2) {
		t.Fatalf("code=%d options=%v stderr=%q", code, options, errOut)
	}
	for _, args := range [][]string{{"--http-endpoint", "off"}, {"--http-tokens", "v2"}, {"--http-put-response-hop-limit", "0"}, {"--http-put-response-hop-limit", "65"}} {
		if code, request, errOut := runInstanceRequest(t, args...); code == 0 || request != nil || !strings.Contains(errOut, args[0]) {
			t.Errorf("%v: code=%d request=%v stderr=%q", args, code, request, errOut)
		}
	}
}
