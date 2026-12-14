// brokered_test.go drives a brokered Runner and BrokerReed against fakeBroker, a scripted listing per poll.

package shuttleengine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// brokerKindCall is one StartKind or Relaunch request a fakeBroker received.
type brokerKindCall struct {
	kind    string
	target  string
	attempt int
}

// brokerArgsCall is one StartKindWith request a fakeBroker received.
type brokerArgsCall struct {
	kind   string
	target string
	args   GatedArgs
}

// fakeBroker is a Broker double that answers each List call from the next scripted listing.
// The last scripted listing repeats, and every request the double received is recorded.
type fakeBroker struct {
	mu       sync.Mutex
	listings []BrokerListing
	next     int
	ticket   BrokerTicket

	listCalls  int
	starts     []Spec
	kindStarts []brokerKindCall
	argsStarts []brokerArgsCall
	relaunches []brokerKindCall
	ends       []string
}

// script replaces the scripted listings and restarts them from the first.
func (b *fakeBroker) script(listings ...BrokerListing) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.listings, b.next = listings, 0
}

func (b *fakeBroker) Start(spec Spec) (BrokerTicket, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.starts = append(b.starts, spec)
	return b.ticket, nil
}

func (b *fakeBroker) StartKind(kind, target string, attempt int) (BrokerTicket, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.kindStarts = append(b.kindStarts, brokerKindCall{kind, target, attempt})
	return b.ticket, nil
}

func (b *fakeBroker) StartKindWith(kind, target string, args GatedArgs) (BrokerTicket, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.argsStarts = append(b.argsStarts, brokerArgsCall{kind, target, args})
	return b.ticket, nil
}

func (b *fakeBroker) StartArbiter(target, envelopePath, reportPath string) (BrokerTicket, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.kindStarts = append(b.kindStarts, brokerKindCall{kind: "loom-arbiter", target: target})
	return b.ticket, nil
}

func (b *fakeBroker) Relaunch(kind, target string) (BrokerTicket, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.relaunches = append(b.relaunches, brokerKindCall{kind: kind, target: target})
	return b.ticket, nil
}

func (b *fakeBroker) End(strand string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ends = append(b.ends, strand)
	return nil
}

func (b *fakeBroker) List() (BrokerListing, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.listCalls++
	if len(b.listings) == 0 {
		return BrokerListing{}, nil
	}
	listing := b.listings[min(b.next, len(b.listings)-1)]
	b.next++
	return listing, nil
}

// requests reports how many Start, StartKind, StartKindWith, End and Relaunch requests the broker received.
func (b *fakeBroker) requests() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.starts) + len(b.kindStarts) + len(b.argsStarts) + len(b.ends) + len(b.relaunches)
}

// brokeredFixture returns a brokered Runner over a fakeBroker scripted with listings, its clock and its worktree.
// The runner's join cap is five seconds of the fake clock.
func brokeredFixture(t *testing.T, listings ...BrokerListing) (*Runner, *fakeBroker, *awaitClock, string) {
	t.Helper()
	worktree := t.TempDir()
	broker := &fakeBroker{listings: listings}
	runner := NewBrokeredRunner(broker, singleEngineSet(&fakeEngine{}), worktree, worktree, defaultConfig, 5*time.Second)
	clock := &awaitClock{fakeClock: newFakeClock(time.Unix(0, 0))}
	runner.SetClock(clock)
	return runner, broker, clock, worktree
}

// writeBrokeredOutput writes an empty file at path, standing for an output file the agent already wrote.
func writeBrokeredOutput(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("write output file: %v", err)
	}
}

// runningBrokerRun returns a listed run with no result whose output files are files.
func runningBrokerRun(id string, files ...string) BrokeredRun {
	return BrokeredRun{ID: id, OutputFiles: files}
}

// doneBrokerResult returns a recorded done result whose run directory is runDir.
func doneBrokerResult(runDir string) *BrokeredResult {
	return &BrokeredResult{Outcome: OutcomeDone, RunDir: runDir}
}

// TestRunner_Brokered pins what a runner built over a broker starts, joins, stops and refuses.
func TestRunner_Brokered(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"RunWithRelativeOutputFileSendsOneAbsoluteStartAndAnswersTheRecordedResult", func(t *testing.T) {
			runner, broker, _, worktree := brokeredFixture(t)
			absolute := filepath.Join(worktree, "out", "a.md")
			broker.ticket = BrokerTicket{RunID: "r1", RunDir: "/started/dir"}
			started := BrokeredRun{ID: "r1", OutputFiles: []string{absolute}, StrandGUID: "g1", StrandName: "writer-1"}
			finished := started
			finished.Result = doneBrokerResult("/result/dir")
			broker.script(BrokerListing{}, BrokerListing{Runs: []BrokeredRun{started}}, BrokerListing{Runs: []BrokeredRun{finished}})

			result, err := runner.Run(Spec{Role: "writer", Prompt: "write it", OutputFiles: []string{filepath.Join("out", "a.md")}})
			if err != nil {
				t.Fatalf("Run() error = %v; want nil", err)
			}
			if len(broker.starts) != 1 {
				t.Fatalf("Start requests = %d; want 1", len(broker.starts))
			}
			if got := broker.starts[0].OutputFiles; !reflect.DeepEqual(got, []string{absolute}) {
				t.Errorf("Start OutputFiles = %v; want [%s]", got, absolute)
			}
			if got := broker.starts[0].Prompt; got != "write it" {
				t.Errorf("Start Prompt = %q; want %q", got, "write it")
			}
			if got := broker.starts[0].Engine; got != "fake" {
				t.Errorf("Start Engine = %q; want the set's default engine fake, which a spec naming none gets", got)
			}
			if result.Outcome != OutcomeDone || result.StrandGUID != "g1" || result.RunDir != "/result/dir" {
				t.Errorf("Run() = outcome %q, strand %q, run dir %q; want done, g1, /result/dir", result.Outcome, result.StrandGUID, result.RunDir)
			}
		}},
		{"RunJoinsARunningRunWithTheSameFilesButNotOneWithARecordedResult", func(t *testing.T) {
			runner, broker, _, worktree := brokeredFixture(t)
			absolute := filepath.Join(worktree, "a.md")
			spec := Spec{Role: "writer", Prompt: "p", OutputFiles: []string{absolute}}

			running := BrokeredRun{ID: "r1", OutputFiles: []string{absolute}, StrandGUID: "g1"}
			finished := running
			finished.Result = doneBrokerResult("/rd")
			broker.script(BrokerListing{Runs: []BrokeredRun{running}}, BrokerListing{Runs: []BrokeredRun{running}}, BrokerListing{Runs: []BrokeredRun{finished}})
			if _, err := runner.Run(spec); err != nil {
				t.Fatalf("Run() over a running run error = %v; want nil", err)
			}
			if len(broker.starts) != 0 {
				t.Errorf("Start requests over a running run = %d; want 0", len(broker.starts))
			}

			broker.ticket = BrokerTicket{RunID: "new"}
			fresh := BrokeredRun{ID: "new", OutputFiles: []string{absolute}, StrandGUID: "g2"}
			freshDone := fresh
			freshDone.Result = doneBrokerResult("/rd2")
			broker.script(
				BrokerListing{Runs: []BrokeredRun{finished}},
				BrokerListing{Runs: []BrokeredRun{finished, fresh}},
				BrokerListing{Runs: []BrokeredRun{finished, freshDone}},
			)
			result, err := runner.Run(spec)
			if err != nil {
				t.Fatalf("Run() over a finished run error = %v; want nil", err)
			}
			if len(broker.starts) != 1 || result.StrandGUID != "g2" {
				t.Errorf("Run() over a finished run sent %d Start requests and answered strand %q; want 1 and g2", len(broker.starts), result.StrandGUID)
			}
		}},
		{"RunRefusesTwoRunningRunsWithTheSameFilesAndJoinsNoneForNoFiles", func(t *testing.T) {
			runner, broker, _, worktree := brokeredFixture(t)
			absolute := filepath.Join(worktree, "a.md")
			broker.script(BrokerListing{Runs: []BrokeredRun{runningBrokerRun("r1", absolute), runningBrokerRun("r2", absolute)}})
			_, err := runner.Run(Spec{Role: "writer", Prompt: "p", OutputFiles: []string{absolute}})
			if err == nil || !strings.Contains(err.Error(), "r1") || !strings.Contains(err.Error(), "r2") {
				t.Fatalf("Run() over two matching runs error = %v; want one naming r1 and r2", err)
			}
			if got := broker.requests(); got != 0 {
				t.Errorf("requests after the refusal = %d; want 0", got)
			}

			broker.ticket = BrokerTicket{RunID: "r9"}
			broker.script(BrokerListing{Runs: []BrokeredRun{{ID: "r1", StrandGUID: "g1"}, {ID: "r9", StrandGUID: "g9"}}})
			started, err := runner.Start(Spec{Role: "writer", Prompt: "p"})
			if err != nil {
				t.Fatalf("Start() with no output file error = %v; want nil", err)
			}
			if got := started.StrandGUID(); got != "g9" {
				t.Errorf("Start() with no output file joined strand %q; want g9", got)
			}
			if len(broker.starts) != 1 {
				t.Errorf("Start requests for a spec with no output file = %d; want 1", len(broker.starts))
			}
		}},
		{"RunKindKeepsPollingWhileOutputFilesExistAndAnswersTheFailedVerdict", func(t *testing.T) {
			runner, broker, clock, worktree := brokeredFixture(t)
			absolute := filepath.Join(worktree, "a.md")
			writeBrokeredOutput(t, absolute)
			broker.ticket = BrokerTicket{RunID: "r1"}
			running := BrokeredRun{ID: "r1", Kind: "loom-step", OutputFiles: []string{absolute}}
			failed := running
			failed.Result = &BrokeredResult{Outcome: OutcomeDone, Gate: &GateOutcome{Passed: false}, Answer: json.RawMessage(`{"verdict":"stop"}`)}
			broker.script(
				BrokerListing{Runs: []BrokeredRun{running}},
				BrokerListing{Runs: []BrokeredRun{running}},
				BrokerListing{Runs: []BrokeredRun{running}},
				BrokerListing{Runs: []BrokeredRun{failed}},
			)

			result, err := runner.RunKind("loom-step", "run-7", 2)
			if err != nil {
				t.Fatalf("RunKind() error = %v; want nil", err)
			}
			if want := (brokerKindCall{"loom-step", "run-7", 2}); len(broker.kindStarts) != 1 || broker.kindStarts[0] != want {
				t.Errorf("StartKind requests = %v; want [%v]", broker.kindStarts, want)
			}
			if result.Gate == nil || result.Gate.Passed {
				t.Errorf("RunKind() gate = %+v; want the recorded failed verdict", result.Gate)
			}
			if got := string(result.Answer); got != `{"verdict":"stop"}` {
				t.Errorf("RunKind() answer = %s; want %s", got, `{"verdict":"stop"}`)
			}
			if got, want := len(clock.sleeps), 3; got != want {
				t.Errorf("polls slept = %d; want %d", got, want)
			}
		}},
		{"RunKindWithHandsTheBrokerItsArgsAndAnswersTheJoinedResult", func(t *testing.T) {
			done := BrokeredRun{ID: "r1", Result: doneBrokerResult("/rd")}
			runner, broker, _, _ := brokeredFixture(t, BrokerListing{Runs: []BrokeredRun{done}})
			broker.ticket = BrokerTicket{RunID: "r1"}
			args := GatedArgs{Step: "merge-stage", Paths: []string{"a.go"}, Batch: 3}

			result, err := runner.RunKindWith("fabric-merge", "wt", args)
			if err != nil {
				t.Fatalf("RunKindWith() error = %v; want nil", err)
			}
			if want := []brokerArgsCall{{"fabric-merge", "wt", args}}; !reflect.DeepEqual(broker.argsStarts, want) {
				t.Errorf("StartKindWith requests = %v; want %v", broker.argsStarts, want)
			}
			if result.Outcome != OutcomeDone || result.RunDir != "/rd" {
				t.Errorf("RunKindWith() = outcome %q, run dir %q; want done, /rd", result.Outcome, result.RunDir)
			}
		}},
		{"RunKindOfAnEndedRunFailsNamingItsID", func(t *testing.T) {
			runner, broker, _, _ := brokeredFixture(t, BrokerListing{Runs: []BrokeredRun{{ID: "r1", Ended: true}}})
			broker.ticket = BrokerTicket{RunID: "r1"}
			if _, err := runner.RunKind("webster", "wt", 0); err == nil || !strings.Contains(err.Error(), "r1") {
				t.Errorf("RunKind() of an ended run error = %v; want one naming r1", err)
			}
		}},
		{"JoinPastItsCapFailsNamingTheRunAndJoinRunReadsItsResultLater", func(t *testing.T) {
			runner, broker, _, _ := brokeredFixture(t, BrokerListing{Runs: []BrokeredRun{{ID: "r1"}}})
			broker.ticket = BrokerTicket{RunID: "r1"}
			_, err := runner.RunKind("webster", "wt", 0)
			if !errors.Is(err, ErrJoinCapPassed) {
				t.Fatalf("RunKind() past the cap error = %v; want ErrJoinCapPassed", err)
			}
			if !strings.Contains(err.Error(), "lym shuttle join r1") {
				t.Errorf("cap error = %q; want it to name `lym shuttle join r1`", err)
			}

			broker.script(BrokerListing{Runs: []BrokeredRun{{ID: "r1", Result: doneBrokerResult("/rd")}}})
			result, err := runner.JoinRun("r1")
			if err != nil || result.Outcome != OutcomeDone {
				t.Errorf("JoinRun(r1) = outcome %q, error %v; want done, nil", result.Outcome, err)
			}
		}},
		{"AttachIfLiveAndProbeGatedFindARunningRunByItsFilesAndAnswerNotFoundWithoutAStart", func(t *testing.T) {
			runner, broker, _, worktree := brokeredFixture(t)
			absolute := filepath.Join(worktree, "a.md")
			broker.script(BrokerListing{
				Strands: []BrokeredStrand{{Name: "writer-1", GUID: "g1", RunDir: "/rd", Live: true}},
				Runs:    []BrokeredRun{{ID: "r1", OutputFiles: []string{absolute}, StrandGUID: "g1", StrandName: "writer-1"}},
			})
			run, found, err := runner.ProbeGated(Spec{OutputFiles: []string{absolute}}, nil)
			if err != nil || !found {
				t.Fatalf("ProbeGated() = found %v, error %v; want a found run", found, err)
			}
			if run.StrandGUID() != "g1" || run.runDir != "/rd" {
				t.Errorf("ProbeGated() handle = strand %q, run dir %q; want g1, /rd", run.StrandGUID(), run.runDir)
			}

			other := filepath.Join(worktree, "other.md")
			if _, found, err := runner.AttachIfLive(Spec{OutputFiles: []string{other}}); found || err != nil {
				t.Errorf("AttachIfLive() of unmatched files = found %v, error %v; want not found", found, err)
			}
			if got := broker.requests(); got != 0 {
				t.Errorf("requests after the probes = %d; want 0", got)
			}
		}},
		{"StartGatedWithGateEntriesAndSendFailMatchingErrNoBrokerRequest", func(t *testing.T) {
			runner, broker, _, _ := brokeredFixture(t, BrokerListing{Strands: []BrokeredStrand{{Name: "writer-1", GUID: "g1", Live: true}}})
			if _, err := runner.StartGated(Spec{Role: "writer", Prompt: "p"}, GateSpec{GateEntry{}}); !errors.Is(err, ErrNoBrokerRequest) {
				t.Errorf("StartGated() with gate entries error = %v; want ErrNoBrokerRequest", err)
			}
			if err := runner.Send("g1", "hello"); !errors.Is(err, ErrNoBrokerRequest) {
				t.Errorf("Send() error = %v; want ErrNoBrokerRequest", err)
			}
			if got := broker.requests(); got != 0 {
				t.Errorf("requests after the refusals = %d; want 0", got)
			}
		}},
		{"StopStrandOfAListedGUIDSendsEndWithItsNameAndAnUnlistedOneFails", func(t *testing.T) {
			runner, broker, _, _ := brokeredFixture(t, BrokerListing{Strands: []BrokeredStrand{{Name: "writer-1", GUID: "g1"}}})
			if err := runner.StopStrand("g1"); err != nil {
				t.Fatalf("StopStrand(g1) error = %v; want nil", err)
			}
			if !reflect.DeepEqual(broker.ends, []string{"writer-1"}) {
				t.Errorf("End requests = %v; want [writer-1]", broker.ends)
			}
			if err := runner.StopStrand("gone"); !errors.Is(err, ErrStrandNotListed) || !strings.Contains(err.Error(), "gone") {
				t.Errorf("StopStrand(gone) error = %v; want ErrStrandNotListed naming gone", err)
			}
			if len(broker.ends) != 1 {
				t.Errorf("End requests after the unlisted stop = %v; want only the first", broker.ends)
			}
		}},
		{"OpenSendsAnUnawaitedStartWithNoPromptAndAnswersItsStrand", func(t *testing.T) {
			runner, broker, _, _ := brokeredFixture(t, BrokerListing{
				Strands: []BrokeredStrand{{Name: "chat-1", GUID: "g1", RunDir: "/rd"}},
				Runs:    []BrokeredRun{{ID: "r1", StrandGUID: "g1", StrandName: "chat-1"}},
			})
			broker.ticket = BrokerTicket{RunID: "r1", RunDir: "/rd"}
			opened, err := runner.Open(OpenSpec{Role: "chat", Skills: []string{"prose"}})
			if err != nil {
				t.Fatalf("Open() error = %v; want nil", err)
			}
			if opened.StrandGUID != "g1" || opened.StrandName != "chat-1" || opened.RunDir != "" {
				t.Errorf("Open() = %+v; want strand g1, name chat-1 and no run dir", opened)
			}
			if len(broker.starts) != 1 || !broker.starts[0].Unawaited || broker.starts[0].Prompt != "" || broker.starts[0].Role != "chat" {
				t.Errorf("Start requests = %+v; want one unawaited start of role chat with no prompt", broker.starts)
			}
		}},
		{"StartOfARunThatRecordedNoStrandFails", func(t *testing.T) {
			runner, broker, _, _ := brokeredFixture(t, BrokerListing{Runs: []BrokeredRun{{ID: "r1", Result: &BrokeredResult{Outcome: "failed", Error: "no tenter"}}}})
			broker.ticket = BrokerTicket{RunID: "r1"}
			spec := Spec{Role: "writer", Prompt: "p"}
			if run, err := runner.Start(spec); run != nil || err == nil || !strings.Contains(err.Error(), "r1") || !strings.Contains(err.Error(), "no tenter") {
				t.Errorf("Start() of a failed run = %v, %v; want no handle and an error naming r1 and its failure", run, err)
			}

			screen := &BrokeredResult{Outcome: OutcomeDied, StartError: "log in first", SetupScreen: true}
			broker.script(BrokerListing{Runs: []BrokeredRun{{ID: "r1", Result: screen}}})
			if _, err := runner.Start(spec); !errors.Is(err, ErrNotStarted) || !errors.Is(err, ErrSetupScreen) || !strings.Contains(err.Error(), "log in first") {
				t.Errorf("Start() of a run that ended on a setup screen error = %v; want ErrNotStarted and ErrSetupScreen carrying the host's text", err)
			}
		}},
		{"StopStepRunsEndsAListedRunThroughTheBroker", func(t *testing.T) {
			runner, broker, _, worktree := brokeredFixture(t, BrokerListing{Strands: []BrokeredStrand{{Name: "writer-1", GUID: "g1", Live: true}}})
			tie := StepTie{StepsDir: filepath.Join(worktree, "steps"), TraceID: "trace-1"}
			runDir := filepath.Join(runDirRoot(defaultConfig, worktree), "r1")
			if err := os.MkdirAll(runDir, 0o755); err != nil {
				t.Fatalf("mkdir run dir: %v", err)
			}
			record := RunState{RunID: "r1", StrandGUID: "g1", StrandName: "writer-1", Outcome: runOutcomeRunning, Step: &tie, OutputFiles: []string{filepath.Join(worktree, "never.md")}}
			if err := saveRunState(runDir, record); err != nil {
				t.Fatalf("saveRunState: %v", err)
			}

			report, err := runner.StopStepRuns(tie)
			if err != nil || !reflect.DeepEqual(report.Stopped, []string{"writer-1"}) || len(report.Failed) != 0 {
				t.Fatalf("StopStepRuns() = %+v, %v; want writer-1 stopped", report, err)
			}
			if !reflect.DeepEqual(broker.ends, []string{"writer-1"}) {
				t.Errorf("End requests = %v; want [writer-1]", broker.ends)
			}
		}},
		{"BrokerReedAnswersStatusAndResolvesANameFromTheListing", func(t *testing.T) {
			_, broker, _, _ := brokeredFixture(t, BrokerListing{Strands: []BrokeredStrand{
				{Name: "writer-1", GUID: "g1", Live: true},
				{Name: "writer-2", GUID: "g2"},
			}})
			reed := NewBrokerReed(broker)
			status, err := reed.Status()
			if err != nil {
				t.Fatalf("Status() error = %v; want nil", err)
			}
			want := []reedengine.StrandStatus{{GUID: "g1", Name: "writer-1", Live: true}, {GUID: "g2", Name: "writer-2"}}
			if !reflect.DeepEqual(status.Strands, want) {
				t.Errorf("Status() strands = %+v; want %+v", status.Strands, want)
			}
			if guid, err := reed.ResolveStrandGUID("writer-2"); err != nil || guid != "g2" {
				t.Errorf("ResolveStrandGUID(writer-2) = %q, %v; want g2, nil", guid, err)
			}
			if _, err := reed.ResolveStrandGUID("missing"); err == nil {
				t.Error("ResolveStrandGUID(missing) error = nil; want one")
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t)
		})
	}
}
