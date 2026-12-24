package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const fileArgumentPrefix = "file://"

// textArgument returns a flag's value, or the contents of the file it names
// as file://path, like the AWS CLI. Paths may be relative, start with ~/, or
// be Windows paths (file://C:\keys\me.pub).
func textArgument(value string, maxBytes int64) (string, error) {
	path, isFile := strings.CutPrefix(value, fileArgumentPrefix)
	if !isFile {
		return value, nil
	}
	// A Windows path in URL form has a slash before the drive letter.
	if runtime.GOOS == "windows" && len(path) > 2 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	path, err := expandHome(path)
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", value, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", value, err)
	}
	if int64(len(data)) > maxBytes {
		return "", fmt.Errorf("%s is larger than %d bytes", value, maxBytes)
	}
	return string(data), nil
}

// expandHome resolves a leading ~/, which shells leave alone inside file://
// arguments and PowerShell leaves alone everywhere.
func expandHome(path string) (string, error) {
	rest, ok := strings.CutPrefix(filepath.ToSlash(path), "~/")
	if !ok {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	return filepath.Join(home, filepath.FromSlash(rest)), nil
}
