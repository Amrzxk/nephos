package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Amrzxk/nephos/internal/service"
)

func TestApplianceCapacity(t *testing.T) {
	dir := t.TempDir()
	meminfo := filepath.Join(dir, "meminfo")
	if err := os.WriteFile(meminfo, []byte("MemTotal:        8000000 kB\nMemFree:  1 kB\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, memoryMax string
		want            int64
		wantErr         bool
	}{
		{name: "limit", memoryMax: "4294967296\n", want: 4 * 4 << 30},
		{name: "unlimited falls back to MemTotal", memoryMax: "max\n", want: 4 * 8000000 << 10},
		{name: "garbage", memoryMax: "lots\n", wantErr: true},
		{name: "zero", memoryMax: "0\n", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name)
			if err := os.WriteFile(path, []byte(tc.memoryMax), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := applianceCapacity(path, meminfo)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("accepted %q", tc.memoryMax)
				}
				return
			}
			want := service.Capacity{InstanceMemoryBytes: tc.want, MaxInstances: service.DefaultMaxInstances}
			if err != nil || got != want {
				t.Fatalf("got %+v err=%v, want %+v", got, err, want)
			}
		})
	}
	if _, err := applianceCapacity(filepath.Join(dir, "missing"), meminfo); err == nil {
		t.Fatal("missing memory.max accepted")
	}
}

func TestProtectFromOOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oom_score_adj")
	if err := os.WriteFile(path, []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := protectFromOOM(path); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "-900" {
		t.Fatalf("oom_score_adj = %q", got)
	}
	if err := protectFromOOM(filepath.Join(t.TempDir(), "missing", "oom_score_adj")); err == nil {
		t.Fatal("unwritable oom_score_adj accepted")
	}
}
