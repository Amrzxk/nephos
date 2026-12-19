//go:build linux

package podman

import (
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Amrzxk/nephos/internal/compute"
)

func TestSupervisorExitsDuringPinningRetainsReapingWitness(t *testing.T) {
	for _, kind := range []string{"after-identity", "before-identity", "missing-exe-not-stat", "fully-reaped"} {
		t.Run(kind, func(t *testing.T) {
			polls, closed := 0, 0
			probe := supervisorProbe{
				open:   func(int) (int, error) { return 99, nil },
				close:  func(int) error { closed++; return nil },
				exited: func(int) (bool, error) { polls++; return kind == "before-identity" || polls > 1, nil },
				stat: func(pid int) (string, string, int, error) {
					if kind == "fully-reaped" && pid == 42 {
						return "", "", 0, os.ErrNotExist
					}
					return "Z", "123", 1, nil
				},
				identity: func(int, compute.Reference, string) (bool, error) {
					if kind == "missing-exe-not-stat" {
						return false, os.ErrNotExist
					}
					return true, nil
				},
			}
			pin, err := pinExecSupervisorUsing(42, testReference, "exec", probe)
			switch kind {
			case "after-identity":
				if err != nil || pin == nil || closed != 0 {
					t.Fatalf("exited identity-bound zombie discarded: pin=%v err=%v closes=%d", pin, err, closed)
				}
			case "fully-reaped":
				if err != nil || pin != nil || closed != 1 {
					t.Fatalf("reaped process: pin=%v err=%v closes=%d", pin, err, closed)
				}
			default:
				if err == nil || pin != nil || closed != 1 {
					t.Fatalf("unbound zombie treated as absence: pin=%v err=%v closes=%d", pin, err, closed)
				}
			}
		})
	}
}

// TestPidfdExitedRetriesEINTR polls a real pidfd through a poll(2) that is
// interrupted twice, as the Go runtime's SIGURG preemption can do. The
// interruption must be retried, not reported as a supervisor failure.
func TestPidfdExitedRetriesEINTR(t *testing.T) {
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Skipf("cannot start a child process for a pidfd: %v", err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	fd, err := unix.PidfdOpen(child.Process.Pid, 0)
	if err != nil {
		t.Skipf("pidfd_open is unavailable on this kernel: %v", err)
	}
	defer unix.Close(fd)
	interrupts := 0
	pollPidfd = func(fds []unix.PollFd, timeout int) (int, error) {
		if interrupts < 2 {
			interrupts++
			return -1, unix.EINTR
		}
		return unix.Poll(fds, timeout)
	}
	t.Cleanup(func() { pollPidfd = unix.Poll })
	if exited, err := pidfdExited(fd); err != nil || exited || interrupts != 2 {
		t.Fatalf("live child: exited=%v err=%v interrupts=%d", exited, err, interrupts)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	if exited, err := pidfdExited(fd); err != nil || !exited {
		t.Fatalf("killed child: exited=%v err=%v", exited, err)
	}
}
