// detachrun_test.go covers the run directory of a detached run without a process or a hub.
// It holds the refusals of `lym gate run-detached`.
// Those refusals leave no exit file and name the gate verbs that start a run of their own.
// It also holds the lease file, the claim and the process-file reads.

package gatecli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestGateRunner_Refusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// A refusal ends before the run is claimed, so it never reaches the card fixer's seams.
	seams := defaultDetachSeams()
	seams.cardFixer = func(detachRequest) (cardFixerKit, bool, error) {
		t.Error("a refused run built a card fixer")
		return cardFixerKit{}, false, nil
	}
	validRequest := detachRequest{Verb: verbTest, Cwd: "/work"}
	tests := []struct {
		name string
		// prepare builds the run directory's files.
		prepare func(t *testing.T, run detachRun)
		want    string
	}{
		{"NoLease", func(t *testing.T, run detachRun) { writeRequest(t, run, validRequest) }, "no live lease"},
		{"PassedLease", func(t *testing.T, run detachRun) {
			writeRequest(t, run, validRequest)
			if err := run.writeLease(time.Now().Add(-time.Minute)); err != nil {
				t.Fatal(err)
			}
		}, "no live lease"},
		{"NoRequest", func(t *testing.T, run detachRun) { writeLiveLease(t, run) }, "request that cannot be read"},
		{"UnknownVerb", func(t *testing.T, run detachRun) {
			writeLiveLease(t, run)
			writeRequest(t, run, detachRequest{Verb: "bogus", Cwd: "/work"})
		}, "bogus"},
		{"CardVerifyWithoutCard", func(t *testing.T, run detachRun) {
			writeLiveLease(t, run)
			writeRequest(t, run, detachRequest{Verb: verbCardVerify, Cwd: "/work"})
		}, "names no card"},
		{"AlreadyClaimed", func(t *testing.T, run detachRun) {
			writeLiveLease(t, run)
			writeRequest(t, run, validRequest)
			if err := run.claim(os.Getpid(), "1"); err != nil {
				t.Fatal(err)
			}
		}, "already claimed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			tt.prepare(t, detachRun{dir: dir})

			var out bytes.Buffer
			command := newCommand(defaultGoBinary, defaultSamplePeriod, defaultPreTierCeiling, time.Minute, defaultRerunDelay, defaultPipeWaitDelay, seams)
			if code := clihelp.ExecuteIn(command, dir, &out, []string{"run-detached", dir}); code != 1 {
				t.Errorf("run-detached exit = %d, stdout %q; want 1", code, out.String())
			}
			for _, want := range []string{tt.want, "lym gate test", "lym gate card-verify"} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("run-detached stdout = %q; want it to name %q", out.String(), want)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, exitFile)); !os.IsNotExist(err) {
				t.Errorf("exit file stat error = %v; want none written", err)
			}
		})
	}
}

// writeLiveLease gives run a lease that holds for the length of a test.
func writeLiveLease(t *testing.T, run detachRun) {
	t.Helper()
	if err := run.writeLease(time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
}

// writeRequest writes request as the run's request file.
func writeRequest(t *testing.T, run detachRun, request detachRequest) {
	t.Helper()
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(run.dir, requestFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDetachRun_LeaseFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, time.March, 4, 10, 0, 0, 0, time.UTC)
	later := now.Add(10 * time.Minute)
	tests := []struct {
		name        string
		prepare     func(t *testing.T, run detachRun)
		wantLapsed  bool
		wantStored  time.Time
		wantHolding bool
	}{
		{"LeaseWrittenAndLaterOneKept", func(t *testing.T, run detachRun) {
			for _, deadline := range []time.Time{later, now.Add(time.Minute)} {
				if err := run.writeLease(deadline); err != nil {
					t.Fatal(err)
				}
			}
		}, false, later, true},
		{"LeaseAbsent", func(*testing.T, detachRun) {}, true, time.Time{}, false},
		{"LeaseUnreadable", func(t *testing.T, run detachRun) {
			if err := os.WriteFile(run.path(leaseFile), []byte("not json"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, false, time.Time{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := detachRun{dir: t.TempDir()}
			tt.prepare(t, run)

			if got := run.leaseLapsed(now); got != tt.wantLapsed {
				t.Errorf("leaseLapsed = %v; want %v", got, tt.wantLapsed)
			}
			if got := run.leaseHolds(now); got != tt.wantHolding {
				t.Errorf("leaseHolds = %v; want %v", got, tt.wantHolding)
			}
			if got, _ := readRunFile[leaseRecord](run.path(leaseFile)); !got.Deadline.Equal(tt.wantStored) {
				t.Errorf("lease deadline = %s; want %s", got.Deadline, tt.wantStored)
			}
		})
	}
}

func TestDetachRun_Claim(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	run := detachRun{dir: t.TempDir()}
	if err := run.claim(42, "start-a"); err != nil {
		t.Fatal(err)
	}
	if got, found := readRunFile[processRecord](run.path(processFile)); !found || got != (processRecord{PID: 42, Start: "start-a"}) {
		t.Errorf("process file = %+v, %v; want the claimed record", got, found)
	}
	if err := run.claim(43, "start-b"); !errors.Is(err, os.ErrExist) {
		t.Errorf("second claim error = %v; want os.ErrExist", err)
	}
}

func TestDetachRun_ReadProcessRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		content   *string
		want      processRecord
		wantFound bool
	}{
		{"Absent", nil, processRecord{}, false},
		{"Undecodable", ptr(""), processRecord{}, false},
		{"Complete", ptr(`{"pid":42,"start":"start-a"}`), processRecord{PID: 42, Start: "start-a"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := detachRun{dir: t.TempDir()}
			if tt.content != nil {
				if err := os.WriteFile(run.path(processFile), []byte(*tt.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got, found := run.readProcessRecord(); found != tt.wantFound || got != tt.want {
				t.Errorf("readProcessRecord = %+v, %v; want %+v, %v", got, found, tt.want, tt.wantFound)
			}
		})
	}
}

// ptr returns a pointer to value.
func ptr(value string) *string { return &value }
