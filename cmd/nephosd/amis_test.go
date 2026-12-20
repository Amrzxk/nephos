package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Amrzxk/nephos/internal/compute"
	"github.com/Amrzxk/nephos/internal/store"
)

type imageRuntime struct {
	compute.Runtime
	present map[string]bool
}

func (r imageRuntime) EnsureImage(_ context.Context, id string) error {
	if r.present[id] {
		return nil
	}
	return errors.New("image missing")
}

func TestRegisterAMIsRequiresImportedImages(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := store.Open(ctx, filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id := strings.Repeat("c", 64)
	manifest := filepath.Join(dir, "amis.json")
	if err := os.WriteFile(manifest, []byte(`[{"name":"ubuntu-24.04","image_id":"`+id+`"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := registerAMIs(ctx, s, imageRuntime{present: map[string]bool{}}, manifest); err == nil || !strings.Contains(err.Error(), "ubuntu-24.04") {
		t.Fatalf("an AMI missing from runtime storage was registered: %v", err)
	}
	if page, err := s.ListAMIPage(ctx, "", 10); err != nil || len(page) != 0 {
		t.Fatalf("refused registration left rows: %+v %v", page, err)
	}
	if err := registerAMIs(ctx, s, imageRuntime{present: map[string]bool{id: true}}, manifest); err != nil {
		t.Fatal(err)
	}
	if page, err := s.ListAMIPage(ctx, "", 10); err != nil || len(page) != 1 || page[0].ImageID != id {
		t.Fatalf("registered: %+v %v", page, err)
	}
	if err := registerAMIs(ctx, s, imageRuntime{}, filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("a missing manifest did not refuse startup")
	}
}
