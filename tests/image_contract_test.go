package tests

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestBuiltinAMIContract pins the SP1/SP4 fixes in the built-in AMI. Each one
// first produced a plausible but wrong result (docs/spikes/SP4-cloud-init-imds.md).
func TestBuiltinAMIContract(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "images", "amis", "ubuntu-24.04", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, required := range []string{
		"libcap2-bin", "setcap -r /usr/bin/ping", // unprivileged ICMP without NET_RAW
		`APT::Sandbox::User "root"`,                                  // apt under userns=auto
		"policy: enabled,found=all,maybe=all,notfound=enabled",       // ds-identify would disable cloud-init
		`metadata_urls: [ "http://169.254.169.254" ]`, "max_wait: 3", // the Nephos IMDS, short wait
		"preserve_hostname: true", "network: {config: disabled}", // hostname and ENI set outside
		"drop = {'install_hotplug'}", "! grep -q install_hotplug /etc/cloud/cloud.cfg", // list merge appends
		"rm -f /etc/ssh/ssh_host_*", "'ExecStartPre='", "ssh-keygen -A", // per-instance host keys
		"/var/lib/dbus/machine-id", ": > /etc/machine-id", // per-instance machine IDs
		"systemctl disable ssh.socket", "PasswordAuthentication no", "PermitRootLogin no",
		"STOPSIGNAL SIGRTMIN+3",
	} {
		if !strings.Contains(text, required) {
			t.Errorf("built-in AMI must contain %q", required)
		}
	}
}

// TestBuiltinAMIPins checks that the base image is pinned by digest and that
// the two dates of the package snapshot name the same moment.
func TestBuiltinAMIPins(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "images", "amis", "ubuntu-24.04", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	find := func(pattern string) string {
		match := regexp.MustCompile("(?m)" + pattern).FindSubmatch(data)
		if match == nil {
			t.Fatalf("built-in AMI has no line matching %s", pattern)
		}
		return string(match[1])
	}
	find(`^FROM ubuntu:24\.04@(sha256:[0-9a-f]{64}) AS base$`)
	snapshot, err := time.Parse("20060102T150405Z", find(`^ARG APT_SNAPSHOT=(\S+)$`))
	if err != nil {
		t.Fatal(err)
	}
	if epoch := find(`^ARG SOURCE_DATE_EPOCH=(\d+)$`); epoch != strconv.FormatInt(snapshot.Unix(), 10) {
		t.Errorf("SOURCE_DATE_EPOCH is %s, but APT_SNAPSHOT is %d", epoch, snapshot.Unix())
	}
}

func TestAppliancePrivatePodmanService(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "images", "appliance", "entrypoint.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"umask 077", "/run/podman", "podman system service --time 0 unix:///run/podman/podman.sock", "--unix-socket /run/podman/podman.sock", "trap cleanup 0"} {
		if !strings.Contains(string(data), required) {
			t.Errorf("missing private runtime startup contract %q", required)
		}
	}
}

func TestApplianceWaitsDaemonBeforeStoppingRuntime(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "images", "appliance", "entrypoint.sh"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	start := strings.Index(text, "cleanup() {")
	if start < 0 {
		t.Fatal("supervisor cleanup missing")
	}
	end := strings.Index(text[start:], "\n}\n")
	if end < 0 {
		t.Fatal("supervisor cleanup missing")
	}
	cleanup := text[start : start+end]
	daemonWait := strings.Index(cleanup, `wait "$daemon_pid"`)
	runtimeStop := strings.Index(cleanup, `kill "$podman_pid"`)
	if daemonWait < 0 || runtimeStop < 0 || daemonWait > runtimeStop {
		t.Fatal("Podman stopped before daemon joined nested stop")
	}
}

func TestApplianceFreshRuntimePreservesGraphroot(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "images", "appliance", "entrypoint.sh"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	firstPodman := strings.Index(text, "podman ")
	for _, path := range []string{"/var/lib/nephos/runroot", "/run/libpod", "/run/crun"} {
		mount := strings.Index(text, "tmpfs "+path)
		if mount < 0 || mount > firstPodman {
			t.Errorf("fresh private tmpfs at %s must precede every Podman command", path)
		}
		if !strings.Contains(text, "mount --make-private "+path) {
			t.Errorf("runtime tmpfs at %s must be private", path)
		}
	}
	storage, err := os.ReadFile(filepath.Join("..", "images", "appliance", "storage.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{`runroot = "/var/lib/nephos/runroot"`, `graphroot = "/var/lib/nephos/containers"`} {
		if !strings.Contains(string(storage), line) {
			t.Errorf("changed stored runtime path: %s", line)
		}
	}
	if strings.Contains(text, "tmpfs /var/lib/nephos/containers") {
		t.Fatal("persistent graphroot hidden by ephemeral mount")
	}
	containers, err := os.ReadFile(filepath.Join("..", "images", "appliance", "containers.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(containers), `tmp_dir = "/run/libpod"`) {
		t.Fatal("libpod temp path must remain pinned to validated rootful default")
	}
}

// TestApplianceImportsAMIByImageID pins the fix for a kept volume: an older
// build under the same tag must not stop a rebuilt AMI from being imported.
func TestApplianceImportsAMIByImageID(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "images", "appliance", "entrypoint.sh"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, required := range []string{"/usr/local/share/nephos/amis.json", `podman image exists "$ami_id"`} {
		if !strings.Contains(text, required) {
			t.Errorf("entrypoint must import the AMI by image ID: missing %q", required)
		}
	}
	if strings.Contains(text, "podman image exists nephos-ubuntu:dev") {
		t.Error("entrypoint still decides the AMI import by tag")
	}
}
