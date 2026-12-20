package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const unexpectedErrorPrologue = "set -Eeuo pipefail\n" +
	`source "$(dirname "${BASH_SOURCE[0]}")/lib/unexpected-error.sh"` + "\n"

// Every suite must name the command and line when set -e stops it outside an
// explicit fail(); otherwise a CI failure leaves no explanation.
func TestEverySuiteReportsUnexpectedErrors(t *testing.T) {
	scripts, err := filepath.Glob("*.sh")
	if err != nil {
		t.Fatal(err)
	}
	if len(scripts) < 7 {
		t.Fatalf("found only %d suites: %v", len(scripts), scripts)
	}
	for _, script := range scripts {
		data, err := os.ReadFile(script)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if !strings.Contains(text, unexpectedErrorPrologue) {
			t.Errorf("%s must start with:\n%s", script, unexpectedErrorPrologue)
		}
		// The ERR trap fires under set +e too, so an expected failure must be
		// captured with `|| status=$?` instead of switching errexit off.
		if strings.Contains(text, "\nset +e") {
			t.Errorf("%s turns errexit off; capture the status with `|| status=$?`", script)
		}
	}
}

func TestUnexpectedErrorTrapNamesCommandAndKeepsExitTrap(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed; the suites themselves need it")
	}
	lib, err := filepath.Abs(filepath.Join("lib", "unexpected-error.sh"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "probe-smoke.sh")
	body := "set -Eeuo pipefail\n" +
		"source " + shellQuote(lib) + "\n" +
		"trap 'echo \"cleanup saw $?\" >&2' EXIT\n" +
		"helper() { return 3; }\n" +
		"quiet() { helper; }\n" +
		"if quiet; then exit 9; fi\n" +
		"quiet || true\n" +
		"x=\"$(quiet)\" || true\n" +
		"[ \"$1\" != pipeline ] || { true | (exit 4) | cat; }\n" +
		"quiet\n"
	if err := os.WriteFile(script, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		arg  string
		want []string
	}{
		{"function", []string{
			"probe-smoke: FAIL unexpected error (exit 3) at line 5 in quiet() called from line 10: return 3\n",
			"cleanup saw 3\n",
		}},
		{"pipeline", []string{
			"probe-smoke: FAIL unexpected error (exit 4) at line 9: cat (pipeline statuses: 0 4 0)\n",
			"cleanup saw 4\n",
		}},
	} {
		t.Run(tc.arg, func(t *testing.T) {
			out, err := exec.Command(bash, script, tc.arg).CombinedOutput()
			if err == nil {
				t.Fatalf("probe exited 0:\n%s", out)
			}
			if got, want := string(out), strings.Join(tc.want, ""); got != want {
				t.Fatalf("stderr mismatch\ngot:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
