// tied_linux_test.go covers the Linux tree kill.
// It tests that Tied.Kill reaches a grandchild, the start-time gate of KillTree, and SelfRecord.
// It spawns real children, which the package's Test Tier Purity allowlist entry admits.
// Process control is the package's subject.

package proc

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// processGone reports whether pid no longer runs; a zombie awaiting reaping by init counts as gone.
func processGone(pid int) bool {
	fields, ok := statFieldsAfterName(pid)
	return !ok || fields[0] == "Z"
}

// waitUntilGone returns once process pid no longer runs, and fails the test if it stays running too long.
func waitUntilGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !processGone(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d is still running", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTiedStopEndsGrandchild(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// stop ends the child's tree; cancel is the context a CommandContext child was started under.
		stop func(t *testing.T, tied *Tied, cancel context.CancelFunc)
	}{
		{"Kill", func(t *testing.T, tied *Tied, _ context.CancelFunc) {
			if err := tied.Kill(); err != nil {
				t.Fatalf("Kill: %v", err)
			}
		}},
		{"context cancel", func(_ *testing.T, _ *Tied, cancel context.CancelFunc) { cancel() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cmd := exec.CommandContext(ctx, "sh", "-c", "sleep 60 & echo $!; wait")
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			tied, err := StartTied(cmd)
			if err != nil {
				t.Fatalf("StartTied: %v", err)
			}
			line, err := bufio.NewReader(stdout).ReadString('\n')
			if err != nil {
				t.Fatalf("read grandchild pid: %v", err)
			}
			grandchild, err := strconv.Atoi(strings.TrimSpace(line))
			if err != nil {
				t.Fatalf("parse grandchild pid %q: %v", line, err)
			}

			tt.stop(t, tied, cancel)
			_ = tied.Wait()
			waitUntilGone(t, grandchild)
		})
	}
}

func TestKillTree(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// startShift moves the recorded start time by this many clock ticks.
		startShift int64
		// leaderDies kills and reaps the group's leader before KillTree, leaving its backgrounded child in the group.
		leaderDies bool
		wantKilled bool
	}{
		{"live group is killed", 0, false, true},
		{"group whose leader is gone is killed through its remaining member", 0, true, true},
		{"group whose leader started at another time than the record is left alone", -1, false, false},
		{"group whose leader is gone and whose members started before the record is left alone", 1 << 40, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cmd := exec.Command("sh", "-c", "sleep 60 & echo $!; wait")
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			tied, err := StartTied(cmd)
			if err != nil {
				t.Fatalf("StartTied: %v", err)
			}
			line, err := bufio.NewReader(stdout).ReadString('\n')
			if err != nil {
				t.Fatalf("read member pid: %v", err)
			}
			member, err := strconv.Atoi(strings.TrimSpace(line))
			if err != nil {
				t.Fatalf("parse member pid %q: %v", line, err)
			}
			record := tied.Record()
			if tt.leaderDies {
				if err := syscall.Kill(record.PID, syscall.SIGKILL); err != nil {
					t.Fatalf("kill leader: %v", err)
				}
				_ = tied.Wait()
			}
			start, err := strconv.ParseInt(record.StartTime, 10, 64)
			if err != nil {
				t.Fatalf("parse start time %q: %v", record.StartTime, err)
			}
			record.StartTime = strconv.FormatInt(start+tt.startShift, 10)

			killed, err := KillTree(record)
			if err != nil {
				t.Fatalf("KillTree: %v", err)
			}
			if killed != tt.wantKilled {
				t.Errorf("KillTree = %v; want %v", killed, tt.wantKilled)
			}
			if !tt.wantKilled {
				if processGone(member) {
					t.Errorf("group member %d died although KillTree reported nothing killed", member)
				}
				if err := tied.Kill(); err != nil {
					t.Fatalf("Kill: %v", err)
				}
			}
			_ = tied.Wait()
			waitUntilGone(t, member)
		})
	}
}

func TestSelfRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	record := SelfRecord()
	if record.PID != os.Getpid() || record.StartTime == "" {
		t.Errorf("SelfRecord() = %+v; want pid %d and a non-empty start time", record, os.Getpid())
	}
}
