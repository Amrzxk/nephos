package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/Amrzxk/nephos/pkg/client"
)

func TestKeyPairCLI(t *testing.T) {
	ctx := context.Background()
	cfg := realResourceAPI(t)
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "me.pem")
	code, out, errOut := runCLIWithAPI(ctx, t, cfg, "key-pair", "create", "me", "--output-file", keyFile, "-o", "json")
	if code != 0 || !strings.Contains(errOut, keyFile) || strings.Contains(out+errOut, "PRIVATE KEY") {
		t.Fatalf("create: code=%d out=%q err=%q", code, out, errOut)
	}
	var pair client.KeyPair
	if err := json.Unmarshal([]byte(out), &pair); err != nil || pair.Name != "me" || pair.KeyType != client.Ed25519 {
		t.Fatalf("created %+v: %v", pair, err)
	}
	private, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.ParsePrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	public := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	if public+" me" != pair.PublicKey {
		t.Fatalf("saved private key belongs to %q, not %q", public, pair.PublicKey)
	}
	if info, err := os.Stat(keyFile); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("key file %v %v", info.Mode(), err)
	}

	pubFile := filepath.Join(dir, "laptop.pub")
	if err := os.WriteFile(pubFile, []byte(public+" me@laptop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := runCLIWithAPI(ctx, t, cfg, "key-pair", "import", "laptop", "--public-key", "file://"+pubFile); code != 0 ||
		!strings.Contains(out, "\tlaptop\ted25519\t"+pair.Fingerprint) {
		t.Fatalf("import: code=%d out=%q err=%q", code, out, errOut)
	}
	if code, out, errOut := runCLIWithAPI(ctx, t, cfg, "key-pair", "list"); code != 0 || strings.Count(out, "\n") != 2 {
		t.Fatalf("list: code=%d out=%q err=%q", code, out, errOut)
	}
	for _, ref := range []string{"me", pair.Id} {
		if code, got, errOut := runCLIWithAPI(ctx, t, cfg, "key-pair", "describe", ref, "-o", "json"); code != 0 || got != out {
			t.Fatalf("describe %s: code=%d out=%q err=%q", ref, code, got, errOut)
		}
	}

	for _, args := range [][]string{
		{"vpc", "create", "lab", "--cidr-block", "10.0.0.0/16"},
		{"subnet", "create", "a", "--vpc", "lab", "--cidr-block", "10.0.1.0/24", "--availability-zone", "local-1a"},
	} {
		if code, _, errOut := runCLIWithAPI(ctx, t, cfg, args...); code != 0 {
			t.Fatal(errOut)
		}
	}
	for name, ref := range map[string]string{"by-name": "me", "by-id": pair.Id} {
		if code, out, errOut := runCLIWithAPI(ctx, t, cfg, "instance", "run", name, "--subnet", "a", "--key-name", ref, "-o", "json"); code != 0 || !strings.Contains(out, `"key_name":"me"`) {
			t.Fatalf("run --key-name %s: code=%d out=%q err=%q", ref, code, out, errOut)
		}
	}
	if code, _, errOut := runCLIWithAPI(ctx, t, cfg, "instance", "run", "x", "--subnet", "a", "--key-name", "nobody"); code == 0 || !strings.Contains(errOut, "InvalidKeyPair.NotFound") {
		t.Fatalf("unknown key name: code=%d err=%q", code, errOut)
	}
	if code, out, errOut := runCLIWithAPI(ctx, t, cfg, "key-pair", "delete", "me"); code != 0 || out != pair.Id+" deleted\n" {
		t.Fatalf("delete: code=%d out=%q err=%q", code, out, errOut)
	}
	if code, _, errOut := runCLIWithAPI(ctx, t, cfg, "key-pair", "describe", "me"); code == 0 || !strings.Contains(errOut, "not found") {
		t.Fatalf("describe deleted: code=%d err=%q", code, errOut)
	}
	code, out, _ = runCLIWithAPI(ctx, t, cfg, "key-pair", "create", "printed", "-o", "json")
	var created client.CreatedKeyPair
	if code != 0 || json.Unmarshal([]byte(out), &created) != nil || !strings.Contains(created.PrivateKey, "PRIVATE KEY") {
		t.Fatalf("create -o json: code=%d", code)
	}
}

// A create that cannot deliver the private key must not leave a key pair, and
// a refused create must not leave a file.
func TestKeyPairCreateFileSafety(t *testing.T) {
	ctx := context.Background()
	cfg := realResourceAPI(t)
	dir := t.TempDir()
	taken := filepath.Join(dir, "taken.pem")
	if err := os.WriteFile(taken, []byte("another key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runCLIWithAPI(ctx, t, cfg, "key-pair", "create", "me", "--output-file", taken); code != 1 || !strings.Contains(errOut, "already exists") {
		t.Fatalf("existing file: code=%d err=%q", code, errOut)
	}
	if data, err := os.ReadFile(taken); err != nil || string(data) != "another key" {
		t.Fatalf("existing file changed: %q %v", data, err)
	}
	if code, _, errOut := runCLIWithAPI(ctx, t, cfg, "key-pair", "create", "me"); code != exitUsage || !strings.Contains(errOut, "--output-file") {
		t.Fatalf("no destination: code=%d err=%q", code, errOut)
	}
	if code, out, _ := runCLIWithAPI(ctx, t, cfg, "key-pair", "list"); code != 0 || out != "" {
		t.Fatalf("a refused create left a key pair: %q", out)
	}
	first := filepath.Join(dir, "first.pem")
	if code, _, errOut := runCLIWithAPI(ctx, t, cfg, "key-pair", "create", "me", "--output-file", first); code != 0 {
		t.Fatal(errOut)
	}
	second := filepath.Join(dir, "second.pem")
	if code, _, errOut := runCLIWithAPI(ctx, t, cfg, "key-pair", "create", "me", "--output-file", second); code != 1 || !strings.Contains(errOut, "InvalidKeyPair.Duplicate") {
		t.Fatalf("duplicate: code=%d err=%q", code, errOut)
	}
	if _, err := os.Stat(second); !os.IsNotExist(err) {
		t.Fatalf("a refused create left %s: %v", second, err)
	}
}

// One lost response must not create a second key pair behind the first, and
// a private key passed to import must never be sent.
func TestKeyPairRequestsAreNotRepeatedOrLeaked(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("Idempotency-Key") != "" {
			t.Error("create sent an Idempotency-Key")
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	cfg := resourceConfig{endpoint: srv.URL, credentialPath: tokenFile(t, testToken())}
	path := filepath.Join(t.TempDir(), "me.pem")
	if code, _, _ := runCLIWithAPI(context.Background(), t, cfg, "key-pair", "create", "me", "--output-file", path); code != 1 || requests != 1 {
		t.Fatalf("create: code=%d requests=%d", code, requests)
	}
	// A lost response may hide a created key pair; a refused connection cannot.
	lost := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	defer lost.Close()
	cfg.endpoint = lost.URL
	if code, _, errOut := runCLIWithAPI(context.Background(), t, cfg, "key-pair", "create", "me", "--output-file", path); code != 1 || !strings.Contains(errOut, "private key is lost") {
		t.Fatalf("lost response: code=%d err=%q", code, errOut)
	}
	lost.Close()
	if code, _, errOut := runCLIWithAPI(context.Background(), t, cfg, "key-pair", "create", "me", "--output-file", path); code != 1 || strings.Contains(errOut, "private key is lost") {
		t.Fatalf("refused connection: code=%d err=%q", code, errOut)
	}
	cfg.endpoint = srv.URL
	secret := "-----BEGIN OPENSSH PRIVATE KEY-----\nAAAA\n-----END OPENSSH PRIVATE KEY-----\n"
	if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runCLIWithAPI(context.Background(), t, cfg, "key-pair", "import", "me", "--public-key", "file://"+path)
	if code != 1 || requests != 1 || !strings.Contains(errOut, "not sent") {
		t.Fatalf("private key import: code=%d requests=%d err=%q", code, requests, errOut)
	}
}

func TestTextArgument(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	path := filepath.Join(home, "a.txt")
	if err := os.WriteFile(path, []byte("contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	for value, want := range map[string]string{
		"plain": "plain", "": "", "file://" + path: "contents", "file://~/a.txt": "contents",
	} {
		if got, err := textArgument(value, 8); err != nil || got != want {
			t.Errorf("%q: %q %v", value, got, err)
		}
	}
	if runtime.GOOS == "windows" {
		if got, err := textArgument("file:///"+filepath.ToSlash(path), 8); err != nil || got != "contents" {
			t.Errorf("file URL: %q %v", got, err)
		}
	}
	if _, err := textArgument("file://"+path, 7); err == nil {
		t.Error("an oversized file was read")
	}
	if _, err := textArgument("file://"+filepath.Join(home, "missing"), 8); err == nil {
		t.Error("a missing file was read")
	}
}
