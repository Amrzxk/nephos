package compute

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadAMIManifest(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name, body string
		ok         bool
	}{
		{"valid", `[{"name":"ubuntu-24.04","description":"d","image_id":"` + id + `"}]`, true},
		{"empty", `[]`, false},
		{"tag", `[{"name":"ubuntu-24.04","image_id":"nephos-ubuntu:dev"}]`, false},
		{"nameless", `[{"image_id":"` + id + `"}]`, false},
		{"garbage", `{`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "amis.json")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			amis, err := ReadAMIManifest(path)
			if (err == nil) != tc.ok || tc.ok && (len(amis) != 1 || amis[0].ImageID != id || amis[0].Description != "d") {
				t.Fatalf("amis=%+v err=%v", amis, err)
			}
		})
	}
	if _, err := ReadAMIManifest(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("a missing manifest was accepted")
	}
}
