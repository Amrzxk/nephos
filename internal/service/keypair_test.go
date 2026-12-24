package service

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// The promise behind "returned once": after a create, no file of the database
// (main file, WAL or shared memory) holds the private key in any encoding.
func TestCreatedPrivateKeyIsNeverStored(t *testing.T) {
	_, s, path := networkFixture(t)
	ctx := context.Background()
	pair, private, err := NewKeyPairs(s, nil).Create(ctx, "me")
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode([]byte(private))
	raw, err := ssh.ParseRawPrivateKey([]byte(private))
	if err != nil || block == nil {
		t.Fatalf("private key: %v", err)
	}
	key, ok := raw.(*ed25519.PrivateKey)
	if !ok {
		t.Fatalf("private key is %T", raw)
	}
	seed := key.Seed()
	files, err := filepath.Glob(path + "*")
	if err != nil {
		t.Fatal(err)
	}
	foundPublic := false
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		foundPublic = foundPublic || bytes.Contains(data, []byte(pair.PublicKey))
		for name, secret := range map[string][]byte{
			"seed": seed, "PEM header": []byte("PRIVATE KEY"), "PEM body": []byte(strings.Split(private, "\n")[2]),
			"base64 seed": []byte(base64.StdEncoding.EncodeToString(seed)), "PEM bytes": block.Bytes,
		} {
			if bytes.Contains(data, secret) {
				t.Errorf("%s holds the private key (%s)", filepath.Base(file), name)
			}
		}
	}
	if !foundPublic {
		t.Fatalf("the scan of %v did not even find the public key", files)
	}
	if got := countTable(t, path, "idempotency_requests"); got != 0 {
		t.Fatalf("create recorded %d replays", got)
	}
}

func TestKeyPairLifecycle(t *testing.T) {
	_, s, _ := networkFixture(t)
	ctx := context.Background()
	keys := NewKeyPairs(s, func() time.Time { return time.Unix(1000, 5) })
	created, private, err := keys.Create(ctx, " me ")
	if err != nil || private == "" || created.Name != "me" || !strings.HasPrefix(created.ID, "key-") || !strings.HasSuffix(created.PublicKey, " me") {
		t.Fatalf("create: %+v %v", created, err)
	}
	imported, err := keys.Import(ctx, "laptop", testRSAKey+" someone@else", "")
	if err != nil || imported.PublicKey != testRSAKey+" laptop" || imported.Fingerprint != testRSAFingerprint {
		t.Fatalf("import: %+v %v", imported, err)
	}
	if got, err := keys.Get(ctx, created.ID); err != nil || got != created {
		t.Fatalf("get %+v, created %+v: %v", got, created, err)
	}
	first, err := keys.List(ctx, 1, "")
	if err != nil || len(first.Items) != 1 || first.NextPageToken == "" {
		t.Fatalf("page 1: %+v %v", first, err)
	}
	second, err := keys.List(ctx, 1, first.NextPageToken)
	if err != nil || len(second.Items) != 1 || second.NextPageToken != "" || second.Items[0].ID == first.Items[0].ID {
		t.Fatalf("page 2: %+v %v", second, err)
	}
	_, _, err = keys.Create(ctx, "me")
	assertCode(t, err, "InvalidKeyPair.Duplicate", 409)
	_, err = keys.Import(ctx, "me", testED25519Key, "")
	assertCode(t, err, "InvalidKeyPair.Duplicate", 409)
	if gone, err := keys.Delete(ctx, created.ID); err != nil || gone != created {
		t.Fatalf("delete: %+v %v", gone, err)
	}
	_, err = keys.Delete(ctx, created.ID)
	assertCode(t, err, "InvalidKeyPair.NotFound", 404)
	_, err = keys.Get(ctx, created.ID)
	assertCode(t, err, "InvalidKeyPair.NotFound", 404)
	if again, _, err := keys.Create(ctx, "me"); err != nil || again.ID == created.ID || again.PublicKey == created.PublicKey {
		t.Fatalf("recreate: %+v %v", again, err)
	}
	events, err := s.EventsAfter(ctx, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for i := range events {
		if events[i].ResourceType == "key_pair" {
			actions = append(actions, events[i].Action)
		}
	}
	if got := strings.Join(actions, " "); got != "created created deleted created" {
		t.Fatalf("events %q", got)
	}
}

func TestKeyPairNames(t *testing.T) {
	_, s, _ := networkFixture(t)
	keys := NewKeyPairs(s, nil)
	for _, name := range []string{"", "  ", "clé", "two\nlines", "tab\there", "\u2028", strings.Repeat("k", 256)} {
		_, _, err := keys.Create(context.Background(), name)
		assertCode(t, err, "InvalidParameterValue", 400)
		_, err = keys.Import(context.Background(), name, testED25519Key, "")
		assertCode(t, err, "InvalidParameterValue", 400)
	}
}

func TestImportReplay(t *testing.T) {
	_, s, _ := networkFixture(t)
	ctx := context.Background()
	keys := NewKeyPairs(s, nil)
	first, err := keys.Import(ctx, "me", testED25519Key, "k1")
	if err != nil {
		t.Fatal(err)
	}
	// Only the comment differs, so this is the same request.
	if again, err := keys.Import(ctx, "me", testED25519Key+" laptop", "k1"); err != nil || again != first {
		t.Fatalf("replay %+v, want %+v: %v", again, first, err)
	}
	_, err = keys.Import(ctx, "me", testRSAKey, "k1")
	assertCode(t, err, "IdempotentParameterMismatch", 409)
}

func TestRunCopiesTheKeyPair(t *testing.T) {
	svc, _, s, _, subnet := instanceFixture(t, "10.0.1.0/24")
	ctx := context.Background()
	keys := NewKeyPairs(s, nil)
	pair, err := keys.Import(ctx, "me", testED25519Key, "")
	if err != nil {
		t.Fatal(err)
	}
	bare, err := svc.Run(ctx, RunInstanceInput{Name: "bare", SubnetID: subnet.ID}, "")
	if err != nil || bare.KeyName != "" || bare.PublicKey != "" {
		t.Fatalf("no key pair: %+v %v", bare, err)
	}
	web, err := svc.Run(ctx, RunInstanceInput{Name: "web", SubnetID: subnet.ID, KeyName: "me"}, "run-1")
	if err != nil || web.KeyName != "me" || web.PublicKey != pair.PublicKey {
		t.Fatalf("run: %+v %v", web, err)
	}
	_, err = svc.Run(ctx, RunInstanceInput{Name: "web", SubnetID: subnet.ID}, "run-1")
	assertCode(t, err, "IdempotentParameterMismatch", 409)
	_, err = svc.Run(ctx, RunInstanceInput{Name: "x", SubnetID: subnet.ID, KeyName: "nobody"}, "")
	assertCode(t, err, "InvalidKeyPair.NotFound", 400)

	// Deleting the key pair, even recreating it with another key, changes
	// nothing for the instance.
	if _, err := keys.Delete(ctx, pair.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := keys.Create(ctx, "me"); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.Get(ctx, web.ID); err != nil || got.KeyName != "me" || got.PublicKey != pair.PublicKey {
		t.Fatalf("after key pair delete: %+v %v", got, err)
	}
	gone, err := svc.TerminateSnapshot(ctx, web.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishInstanceTermination(ctx, gone); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.Get(ctx, web.ID); err != nil || got.KeyName != "me" || got.PublicKey != "" {
		t.Fatalf("terminated: %+v %v", got, err)
	}
}

func TestResetRemovesKeyPairs(t *testing.T) {
	r, _, _, s := resetFixture(t, &fakeVerifier{result: clean()})
	ctx := context.Background()
	keys := NewKeyPairs(s, nil)
	keys.GuardResets(r.guard)
	if _, _, err := keys.Create(ctx, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if page, err := keys.List(ctx, 0, ""); err != nil || len(page.Items) != 0 {
		t.Fatalf("after reset: %+v %v", page.Items, err)
	}
	r.guard.begin()
	_, _, err := keys.Create(ctx, "during")
	assertCode(t, err, "ResetInProgress", 409)
	_, err = keys.Import(ctx, "during", testED25519Key, "")
	assertCode(t, err, "ResetInProgress", 409)
	r.guard.end()
	if _, _, err := keys.Create(ctx, "after"); err != nil {
		t.Fatal(err)
	}
}
