package appliance

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// CreatePrivateFile creates a new file that only the current user can read,
// for a secret such as an SSH private key. It never opens or replaces an
// existing path, and fails when the filesystem cannot keep the file private,
// as on a Windows drive mounted in WSL without metadata.
func CreatePrivateFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("%s already exists; refusing to overwrite it", path)
	}
	if err != nil {
		return nil, fmt.Errorf("create private file: %w", err)
	}
	if err := makePrivate(f); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("cannot keep %s private: %w; choose a path on a filesystem with owner-only permissions, such as your home directory", path, err)
	}
	return f, nil
}

func makePrivate(f *os.File) error {
	if err := restrictToOwner(f); err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	return checkPrivate(info)
}
