package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Amrzxk/nephos/pkg/client"
)

func TestInstanceCLI(t *testing.T) {
	ctx := context.Background()
	cfg := realResourceAPI(t)
	for _, args := range [][]string{
		{"vpc", "create", "VPC", "--cidr-block", "10.0.0.0/16"},
		{"subnet", "create", "Subnet α", "--vpc", "VPC", "--cidr-block", "10.0.1.0/24", "--availability-zone", "local-1a"},
	} {
		if code, _, errOut := runCLIWithAPI(ctx, t, cfg, args...); code != 0 {
			t.Fatal(errOut)
		}
	}
	code, out, errOut := runCLIWithAPI(ctx, t, cfg, "instance", "run", "Server α", "--subnet", "Subnet α", "-o", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("run code=%d out=%q err=%q", code, out, errOut)
	}
	var instance client.Instance
	if err := json.Unmarshal([]byte(out), &instance); err != nil {
		t.Fatal(err)
	}
	if instance.Name != "Server α" || instance.PrivateIp == nil || *instance.PrivateIp != "10.0.1.4" || instance.State != client.InstanceStatePending {
		t.Fatalf("instance %+v", instance)
	}
	for _, ref := range []string{instance.Id, instance.Name} {
		code, got, errOut := runCLIWithAPI(ctx, t, cfg, "instance", "describe", ref, "-o", "json")
		if code != 0 || got != out || errOut != "" {
			t.Fatalf("describe %q: %d %q %q", ref, code, got, errOut)
		}
	}
	if code, _, _ := runCLIWithAPI(ctx, t, cfg, "instance", "describe", "server α"); code == 0 {
		t.Fatal("case-insensitive lookup")
	}
	if code, listed, errOut := runCLIWithAPI(ctx, t, cfg, "instance", "list", "--limit", "1", "-o", "json"); code != 0 || !strings.Contains(listed, instance.Id) {
		t.Fatalf("list %d %q", code, errOut)
	}
	if code, terminated, errOut := runCLIWithAPI(ctx, t, cfg, "instance", "terminate", instance.Name, "-o", "json"); code != 0 || !strings.Contains(terminated, "shutting-down") {
		t.Fatalf("terminate %d %q %q", code, terminated, errOut)
	}
}

func TestInstanceCLIReplayAndPagedLookup(t *testing.T) {
	var keys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/subnets/subnet-00000000000000001"):
			fmt.Fprint(w, `{"id":"subnet-00000000000000001"}`)
		case r.Method == http.MethodPost:
			keys = append(keys, r.Header.Get("Idempotency-Key"))
			if len(keys) == 1 {
				w.WriteHeader(503)
				return
			}
			w.WriteHeader(201)
			fmt.Fprint(w, `{"id":"i-00000000000000001","name":"Server α","state":"pending"}`)
		case strings.HasSuffix(r.URL.Path, "/instances"):
			if r.URL.Query().Get("page_token") == "" {
				fmt.Fprint(w, `{"items":[],"next_page_token":"next"}`)
			} else {
				fmt.Fprint(w, `{"items":[{"id":"i-00000000000000001","name":"Server α"}]}`)
			}
		default:
			fmt.Fprint(w, `{"id":"i-00000000000000001","name":"Server α","state":"running"}`)
		}
	}))
	defer srv.Close()
	cfg := resourceConfig{endpoint: srv.URL, credentialPath: tokenFile(t, testToken())}
	if code, _, errOut := runCLIWithAPI(context.Background(), t, cfg, "instance", "run", "Server α", "--subnet", "subnet-00000000000000001"); code != 0 {
		t.Fatal(errOut)
	}
	if len(keys) != 2 || keys[0] == "" || keys[0] != keys[1] {
		t.Fatalf("retry keys=%v", keys)
	}
	if code, out, errOut := runCLIWithAPI(context.Background(), t, cfg, "instance", "describe", "Server α", "-o", "json"); code != 0 || !strings.Contains(out, "running") {
		t.Fatalf("paged lookup %d %q %q", code, out, errOut)
	}
}

func TestInstanceWait(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
		deleting, cancel bool
	}{
		{"running", `{"id":"i-1","state":"running"}`, "", 200, false, false},
		{"failed", `{"id":"i-1","state":"failed","state_reason":"hook failed"}`, "hook failed", 200, false, false},
		{"timeout", `{"id":"i-1","state":"pending"}`, "timed out", 200, false, false},
		{"deleted", `{}`, "", 404, true, false},
		{"canceled", `{}`, "canceled", 200, false, true},
		{"unauthorized", `{"code":"Unauthorized","message":"invalid credential"}`, "Unauthorized", 401, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()
			api, _, err := newResourceClient(resourceConfig{endpoint: srv.URL, credentialPath: tokenFile(t, testToken())})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancel {
				cancel()
			}
			// Only the timeout case may expire; the others answer at once and
			// get a generous deadline so slow CI runners cannot flake them.
			timeout := 10 * time.Second
			if tc.name == "timeout" {
				timeout = 20 * time.Millisecond
			}
			_, err = waitInstance(ctx, api, "i-1", tc.deleting, timeout, time.Millisecond)
			if tc.want == "" && err != nil {
				t.Fatal(err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), testToken())) {
				t.Fatalf("wait err=%v", err)
			}
		})
	}
}

func TestInstanceCLIInstanceType(t *testing.T) {
	ctx := context.Background()
	cfg := realResourceAPI(t)
	for _, args := range [][]string{
		{"vpc", "create", "vpc", "--cidr-block", "10.0.0.0/16"},
		{"subnet", "create", "subnet", "--vpc", "vpc", "--cidr-block", "10.0.1.0/24", "--availability-zone", "local-1a"},
	} {
		if code, _, errOut := runCLIWithAPI(ctx, t, cfg, args...); code != 0 {
			t.Fatal(errOut)
		}
	}
	for _, tc := range []struct{ name, flag, want string }{
		{name: "default", want: "t3.micro"},
		{name: "small", flag: "t3.small", want: "t3.small"},
	} {
		args := []string{"instance", "run", tc.name, "--subnet", "subnet", "-o", "json"}
		if tc.flag != "" {
			args = append(args, "--instance-type", tc.flag)
		}
		code, out, errOut := runCLIWithAPI(ctx, t, cfg, args...)
		var instance client.Instance
		if code != 0 || json.Unmarshal([]byte(out), &instance) != nil || string(instance.InstanceType) != tc.want {
			t.Fatalf("%s: code=%d out=%q err=%q", tc.name, code, out, errOut)
		}
	}
	code, _, errOut := runCLIWithAPI(ctx, t, cfg, "instance", "run", "big", "--subnet", "subnet", "--instance-type", "m5.large")
	if code == 0 || !strings.Contains(errOut, "InvalidParameterValue") {
		t.Fatalf("unknown type: code=%d err=%q", code, errOut)
	}
}

func TestInstanceCLICapacityIsNotRetried(t *testing.T) {
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost {
			fmt.Fprint(w, `{"id":"subnet-00000000000000001"}`)
			return
		}
		posts++
		w.WriteHeader(503)
		fmt.Fprint(w, `{"code":"InsufficientInstanceCapacity","message":"not enough memory for t3.medium"}`)
	}))
	defer srv.Close()
	cfg := resourceConfig{endpoint: srv.URL, credentialPath: tokenFile(t, testToken())}
	code, _, errOut := runCLIWithAPI(context.Background(), t, cfg, "instance", "run", "big", "--subnet", "subnet-00000000000000001", "--instance-type", "t3.medium")
	if code == 0 || posts != 1 || !strings.Contains(errOut, "InsufficientInstanceCapacity") {
		t.Fatalf("code=%d posts=%d err=%q", code, posts, errOut)
	}
}

func TestInstanceCLIPowerVerbs(t *testing.T) {
	ctx := context.Background()
	cfg := realResourceAPI(t)
	for _, args := range [][]string{
		{"vpc", "create", "vpc", "--cidr-block", "10.0.0.0/16"},
		{"subnet", "create", "subnet", "--vpc", "vpc", "--cidr-block", "10.0.1.0/24", "--availability-zone", "local-1a"},
		{"instance", "run", "web", "--subnet", "subnet"},
	} {
		if code, _, errOut := runCLIWithAPI(ctx, t, cfg, args...); code != 0 {
			t.Fatal(errOut)
		}
	}
	code, out, errOut := runCLIWithAPI(ctx, t, cfg, "instance", "stop", "web", "-o", "json")
	var instance client.Instance
	if code != 0 || json.Unmarshal([]byte(out), &instance) != nil || instance.State != client.InstanceStateStopping {
		t.Fatalf("stop by name: code=%d out=%q err=%q", code, out, errOut)
	}
	// No reconciler runs here, so the instance stays stopping.
	for _, verb := range []string{"start", "reboot"} {
		code, _, errOut = runCLIWithAPI(ctx, t, cfg, "instance", verb, "web")
		if code == 0 || !strings.Contains(errOut, "IncorrectInstanceState") {
			t.Fatalf("%s of a stopping instance: code=%d err=%q", verb, code, errOut)
		}
	}
	if code, _, errOut = runCLIWithAPI(ctx, t, cfg, "instance", "stop"); code != exitUsage {
		t.Fatalf("stop without a name: code=%d err=%q", code, errOut)
	}
}

func TestInstanceCLIPowerWait(t *testing.T) {
	for _, tc := range []struct {
		verb, path string
		// states served by GET, in order; generation 2 is the request's.
		states []string
		want   client.InstanceState
	}{
		{"stop", "/stop", []string{`"stopping","generation":2,"observed_generation":1`, `"stopped","generation":2,"observed_generation":2`}, client.InstanceStateStopped},
		{"start", "/start", []string{`"pending","generation":2,"observed_generation":1`, `"running","generation":2,"observed_generation":2`}, client.InstanceStateRunning},
		// A reboot keeps the state running; only observed_generation shows it finished.
		{"reboot", "/reboot", []string{`"running","generation":2,"observed_generation":1`, `"running","generation":2,"observed_generation":2`}, client.InstanceStateRunning},
	} {
		t.Run(tc.verb, func(t *testing.T) {
			gets := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				const id = "i-0123456789abcdef0"
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/v1/workspaces/default/instances/"+id+tc.path:
					w.WriteHeader(http.StatusAccepted)
					fmt.Fprintf(w, `{"id":%q,"state":%s}`, id, tc.states[0])
				case r.Method == http.MethodGet:
					// The first GET resolves the ID; the wait then sees the
					// transitional state once more before the final one.
					state := tc.states[max(0, min(gets-1, len(tc.states)-1))]
					gets++
					fmt.Fprintf(w, `{"id":%q,"state":%s}`, id, state)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()
			cfg := resourceConfig{endpoint: srv.URL, credentialPath: tokenFile(t, testToken()), pollInterval: time.Millisecond}
			code, out, errOut := runCLIWithAPI(context.Background(), t, cfg, "instance", tc.verb, "i-0123456789abcdef0", "--wait", "-o", "json")
			var instance client.Instance
			if code != 0 || json.Unmarshal([]byte(out), &instance) != nil || instance.State != tc.want || instance.ObservedGeneration != 2 {
				t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
			}
			if gets != 3 {
				t.Fatalf("wait returned after %d GETs; it must poll past the transitional state", gets)
			}
		})
	}
}

// terminatedAPI serves one live and one terminated instance named web, plus
// a terminated-only name, the way the API lists them for an hour.
func terminatedAPI(t *testing.T) resourceConfig {
	t.Helper()
	const live, gone, old = "i-0000000000000000a", "i-0000000000000000b", "i-0000000000000000c"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/workspaces/default/instances":
			fmt.Fprintf(w, `{"items":[
				{"id":%q,"name":"web","state":"running","subnet_id":"subnet-1","private_ip":"10.0.1.5","eni_id":"eni-1"},
				{"id":%q,"name":"web","state":"terminated"},
				{"id":%q,"name":"old","state":"terminated"}]}`, live, gone, old)
		case "/v1/workspaces/default/instances/" + live + "/console-output":
			fmt.Fprintf(w, `{"instance_id":%q,"output":"Welcome to Ubuntu\r\n","timestamp":"2026-12-20T10:00:00Z"}`, live)
		case "/v1/workspaces/default/instances/" + old:
			if r.Method == http.MethodDelete {
				w.WriteHeader(http.StatusAccepted)
			}
			fmt.Fprintf(w, `{"id":%q,"name":"old","state":"terminated","generation":2,"observed_generation":2}`, old)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"code":"InvalidInstanceID.NotFound","message":"instance does not exist"}`)
		}
	}))
	t.Cleanup(srv.Close)
	return resourceConfig{endpoint: srv.URL, credentialPath: tokenFile(t, testToken()), pollInterval: time.Millisecond}
}

func TestInstanceCLITerminatedInstances(t *testing.T) {
	ctx := context.Background()
	cfg := terminatedAPI(t)
	// The live instance wins its name; a terminated-only name still resolves.
	code, out, errOut := runCLIWithAPI(ctx, t, cfg, "instance", "console-output", "web")
	if code != 0 || out != "Welcome to Ubuntu\r\n" {
		t.Fatalf("console-output by a shared name: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCLIWithAPI(ctx, t, cfg, "instance", "console-output", "web", "-o", "json")
	var envelope client.ConsoleOutput
	if code != 0 || json.Unmarshal([]byte(out), &envelope) != nil || envelope.InstanceId != "i-0000000000000000a" {
		t.Fatalf("console-output json: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCLIWithAPI(ctx, t, cfg, "instance", "terminate", "old", "--wait", "-o", "json")
	if code != 0 || !strings.Contains(out, `"terminated"`) {
		t.Fatalf("terminate --wait of a terminated instance: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCLIWithAPI(ctx, t, cfg, "instance", "list")
	want := "i-0000000000000000a\tweb\tsubnet-1\t10.0.1.5\trunning\n" +
		"i-0000000000000000b\tweb\t-\t-\tterminated\n" +
		"i-0000000000000000c\told\t-\t-\tterminated\n"
	if code != 0 || out != want {
		t.Fatalf("human list: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestResolveInstancePrefersLiveNames(t *testing.T) {
	for _, tc := range []struct {
		name, items, want, wantErr string
	}{
		{"live beats terminated", `[{"id":"i-1","name":"web","state":"terminated"},{"id":"i-2","name":"web","state":"running"}]`, "i-2", ""},
		{"terminated only", `[{"id":"i-1","name":"web","state":"terminated"}]`, "i-1", ""},
		{"several terminated", `[{"id":"i-1","name":"web","state":"terminated"},{"id":"i-2","name":"web","state":"terminated"}]`, "", "use an ID"},
		{"two live", `[{"id":"i-1","name":"web","state":"running"},{"id":"i-2","name":"web","state":"stopped"}]`, "", "ambiguous"},
		{"absent", `[]`, "", "not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"items":%s}`, tc.items)
			}))
			defer srv.Close()
			api, _, err := newResourceClient(resourceConfig{endpoint: srv.URL, credentialPath: tokenFile(t, testToken())})
			if err != nil {
				t.Fatal(err)
			}
			got, err := resolveInstance(context.Background(), api, "web")
			if got != tc.want || (tc.wantErr == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got %q err=%v, want %q err~%q", got, err, tc.want, tc.wantErr)
			}
		})
	}
}
