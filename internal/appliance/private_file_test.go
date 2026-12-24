package appliance

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCreatePrivateFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "me.pem")
	f, err := CreatePrivateFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("secret"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no mode bits; restrictToOwner sets the ACL there.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
	if _, err := CreatePrivateFile(path); err == nil {
		t.Fatal("an existing file was opened")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "secret" {
		t.Fatalf("existing file changed: %q %v", data, err)
	}
	if _, err := CreatePrivateFile(filepath.Join(dir, "missing", "me.pem")); err == nil {
		t.Fatal("a missing directory was accepted")
	}
	if runtime.GOOS == "windows" {
		return // creating symlinks needs a privilege there
	}
	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "link.pem")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := CreatePrivateFile(link); err == nil {
		t.Fatal("a dangling symlink was followed")
	}
	if _, err := os.Lstat(target); err == nil {
		t.Fatal("the symlink's target was created")
	}
}
