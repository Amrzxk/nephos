package store

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
)

func TestKeyPairRows(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	pair := func(n int) model.KeyPair {
		return model.KeyPair{ID: fmt.Sprintf("key-%017x", n), WorkspaceID: "default", Name: fmt.Sprintf("k%d", n),
			KeyType: model.KeyTypeED25519, PublicKey: "ssh-ed25519 AAAA k", Fingerprint: "f", CreatedAt: time.Unix(1000, 0).UTC()}
	}
	insert := func(p model.KeyPair) error {
		return s.WithTx(ctx, func(tx *Tx) error { return tx.InsertKeyPair(ctx, p) })
	}
	// More than one purge page.
	for n := range 205 {
		if err := insert(pair(n)); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.GetKeyPair(ctx, "default", pair(7).ID); err != nil || got != pair(7) {
		t.Fatalf("get: %+v %v", got, err)
	}
	duplicate := pair(900)
	duplicate.Name = "k1"
	if err := insert(duplicate); !IsUniqueViolation(err) {
		t.Fatalf("duplicate name: %v", err)
	}
	// The schema itself refuses a second authorized_keys line and any other
	// key material.
	for _, bad := range []string{"ssh-ed25519 AAAA k\nssh-rsa BBBB k", "-----BEGIN OPENSSH PRIVATE KEY-----"} {
		p := pair(901)
		p.PublicKey = bad
		if err := insert(p); err == nil || !strings.Contains(err.Error(), "CHECK") {
			t.Fatalf("stored %q: %v", bad, err)
		}
	}
	if n, err := s.PurgeKeyPairs(ctx, "default", time.Unix(2000, 0)); err != nil || n != 205 {
		t.Fatalf("purge: %d %v", n, err)
	}
	if page, err := s.ListKeyPairPage(ctx, "default", "", 10); err != nil || len(page) != 0 {
		t.Fatalf("after purge: %+v %v", page, err)
	}
}
