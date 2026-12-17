// client_test.go pins the Client over a creel daemon run in process: the requests it sends and the listing it maps.

package strandbroker_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/strandbroker"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordingBroker keeps the verb and request of its last call and answers the bytes a test sets.
type recordingBroker struct {
	mu      sync.Mutex
	verb    string
	request strandbroker.Request
	answer  []byte
}

func (b *recordingBroker) Serve(_ context.Context, verb string, _ creelengine.BrokerPeer, request json.RawMessage) (json.RawMessage, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.verb = verb
	b.request = strandbroker.Request{}
	if err := json.Unmarshal(request, &b.request); err != nil {
		return nil, err
	}
	return json.RawMessage(b.answer), nil
}

// last answers the verb and request of the last call.
func (b *recordingBroker) last() (string, strandbroker.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.verb, b.request
}

// answerWith sets the answer the next call returns.
func (b *recordingBroker) answerWith(t *testing.T, answer strandbroker.Answer) {
	t.Helper()
	encoded, err := json.Marshal(answer)
	if err != nil {
		t.Fatalf("encode the answer: %v", err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.answer = encoded
}

// serveBroker runs creel's daemon in process over a temp geometry with broker, and returns a client of it.
func serveBroker(t *testing.T, broker creelengine.Broker) *creelengine.Client {
	t.Helper()
	dir, err := lymtemp.MkdirTemp("c")
	if err != nil {
		t.Fatalf("lymtemp.MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	state := filepath.Join(dir, "state")
	geometry := creelengine.Geometry{
		HubPath: filepath.Join(dir, "hub"), Shortname: "ly", StateDir: state,
		JournalDir: filepath.Join(state, "journal"), LockPath: filepath.Join(state, "daemon.lock"),
		SocketPath: filepath.Join(dir, "s.sock"), DaemonLogPath: filepath.Join(state, "daemon.log"),
	}
	clock := creelfake.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	ready := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	options := creelengine.Options{
		Geometry: geometry, Delivery: creelfake.NewDelivery(), Clock: clock, GOOS: runtime.GOOS, Broker: broker,
		Ready: func() { close(ready) },
	}
	go func() { done <- creelengine.Run(ctx, options) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("the daemon ended before it listened: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the daemon did not listen")
	}
	return creelengine.NewClient(geometry, creelengine.Claim{}, nil, clock)
}

func TestClient_SpeaksTheBrokerVerbs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the broker places its caller from the peer's process, which only linux reads")
	}
	broker := &recordingBroker{}
	client := strandbroker.NewClient(serveBroker(t, broker), time.Minute)

	t.Run("StartCarriesTheSpecWithItsRefusedFieldsAndThePromptAsText", func(t *testing.T) {
		broker.answerWith(t, strandbroker.Answer{RunID: "run-1", ShuttleRunDir: "/w/.lym/shuttle"})
		spec := shuttleengine.Spec{
			Prompt: "do the thing", OutputFiles: []string{"/w/out.md"}, NameOverride: "implementer-7", Role: "implementer",
			ModelChoice: shuttleengine.ModelChoice{Engine: "claude", Model: "opus"}, OutsideTenter: true,
		}
		ticket, err := client.Start(spec)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		if want := (shuttleengine.BrokerTicket{RunID: "run-1", RunDir: "/w/.lym/shuttle"}); ticket != want {
			t.Errorf("Start ticket = %+v; want %+v", ticket, want)
		}
		verb, request := broker.last()
		want := strandbroker.Request{
			Spec: &strandbroker.Spec{
				Role: "implementer", Engine: "claude", Model: "opus", OutputFiles: []string{"/w/out.md"}, NameOverride: "implementer-7",
				OutsideTenter: true,
			},
			Prompt: "do the thing",
		}
		if verb != creelengine.VerbBrokerStart || !reflect.DeepEqual(request, want) {
			t.Errorf("Start sent %s %+v; want %s %+v", verb, request, creelengine.VerbBrokerStart, want)
		}
	})

	t.Run("StartKindEndAndRelaunchSendTheirTargetsAndNoSpec", func(t *testing.T) {
		broker.answerWith(t, strandbroker.Answer{RunID: "run-2"})
		tests := []struct {
			name      string
			call      func() error
			wantVerb  string
			wantAsked strandbroker.Request
		}{
			{
				"StartKind", func() error { _, err := client.StartKind("loom-step", "w", 2); return err }, creelengine.VerbBrokerStart,
				strandbroker.Request{Gated: strandbroker.KindLoomStep, Target: "w", Attempt: 2},
			},
			{
				"StartKindWith", func() error {
					_, err := client.StartKindWith("fabric-merge", "w", shuttleengine.GatedArgs{Step: "merge-stage", Paths: []string{"a.go"}, Batch: 3})
					return err
				}, creelengine.VerbBrokerStart,
				strandbroker.Request{Gated: "fabric-merge", Target: "w", Step: "merge-stage", Paths: []string{"a.go"}, Batch: 3},
			},
			{
				"StartArbiter", func() error { _, err := client.StartArbiter("w", "/w/step.json", "/w/report.md"); return err }, creelengine.VerbBrokerStart,
				strandbroker.Request{Gated: strandbroker.KindLoomArbiter, Target: "w", Envelope: "/w/step.json", Report: "/w/report.md"},
			},
			{
				"Relaunch", func() error { _, err := client.Relaunch("replay", "ly-x"); return err }, creelengine.VerbBrokerRelaunch,
				strandbroker.Request{Relaunch: strandbroker.RelaunchReplay, Target: "ly-x"},
			},
			{
				"End", func() error { return client.End("ly-x") }, creelengine.VerbBrokerEnd,
				strandbroker.Request{Target: "ly-x"},
			},
		}
		for _, tt := range tests {
			if err := tt.call(); err != nil {
				t.Fatalf("%s: %v", tt.name, err)
			}
			verb, request := broker.last()
			if verb != tt.wantVerb || !reflect.DeepEqual(request, tt.wantAsked) {
				t.Errorf("%s sent %s %+v; want %s %+v", tt.name, verb, request, tt.wantVerb, tt.wantAsked)
			}
		}
	})

	t.Run("GitSendsItsOperationAndAnswersWhatGitAnswered", func(t *testing.T) {
		wantAnswer := strandbroker.GitAnswer{ExitCode: 1, Stdout: "out\n", Stderr: "err\n", Commit: "landed", Skip: "dirty", SkipDetail: "detail"}
		broker.answerWith(t, strandbroker.Answer{Git: &wantAnswer})
		sent := strandbroker.GitRequest{Op: "reset", Pathspecs: []string{"a.go"}, Message: "a message", Target: "0123"}
		got, err := client.Git(sent)
		if err != nil {
			t.Fatalf("Git: %v", err)
		}
		if got != wantAnswer {
			t.Errorf("Git() = %+v; want %+v", got, wantAnswer)
		}
		verb, request := broker.last()
		if want := (strandbroker.Request{Git: &sent}); verb != creelengine.VerbBrokerGit || !reflect.DeepEqual(request, want) {
			t.Errorf("Git sent %s %+v; want %s %+v", verb, request, creelengine.VerbBrokerGit, want)
		}
	})

	t.Run("SandboxSendsItsRowAndAnswersTheChildsStatusAndOutputs", func(t *testing.T) {
		wantAnswer := strandbroker.SandboxAnswer{ExitStatus: 3, Stdout: []byte("out\n"), Stderr: []byte("err\n"), StderrCut: true}
		broker.answerWith(t, strandbroker.Answer{Sandbox: &wantAnswer})
		sent := strandbroker.SandboxRequest{
			Target: "sb", Row: "tender pause", Slug: "t1", Flags: []strandbroker.SandboxFlag{{Name: "why", Value: "trial"}},
		}
		got, err := client.Sandbox(sent)
		if err != nil {
			t.Fatalf("Sandbox: %v", err)
		}
		if !reflect.DeepEqual(got, wantAnswer) {
			t.Errorf("Sandbox() = %+v; want %+v", got, wantAnswer)
		}
		verb, request := broker.last()
		if want := (strandbroker.Request{Sandbox: &sent}); verb != creelengine.VerbBrokerSandbox || !reflect.DeepEqual(request, want) {
			t.Errorf("Sandbox sent %s %+v; want %s %+v", verb, request, creelengine.VerbBrokerSandbox, want)
		}
	})

	t.Run("ListMapsEndedRunsAndRecordedResultsOntoShuttlesListing", func(t *testing.T) {
		broker.answerWith(t, strandbroker.Answer{Listing: strandbroker.Listing{
			Strands: []strandbroker.ListedStrand{{GUID: "g1", Name: "ly-x", Starter: "ly-y", Live: true, RunDir: "/r"}},
			Runs: []strandbroker.ListedRun{
				{BrokeredRun: strandbroker.BrokeredRun{ID: "a", Kind: strandbroker.KindLoomStep}, EndedNoResult: true},
				{BrokeredRun: strandbroker.BrokeredRun{
					ID: "b", OutputFiles: []string{"/w/out.md"}, Strand: strandbroker.RunStrand{GUID: "g2", Name: "ly-z", RunDir: "/r2"},
					Result: &strandbroker.RunResult{
						Outcome: "done", GateVerdict: "fail", Answer: json.RawMessage(`{"k":1}`), ShuttleRunDir: "/r2", Error: "gate failed",
					},
				}},
			},
		}})
		got, err := client.List()
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		want := shuttleengine.BrokerListing{
			Strands: []shuttleengine.BrokeredStrand{{Name: "ly-x", GUID: "g1", Starter: "ly-y", RunDir: "/r", Live: true}},
			Runs: []shuttleengine.BrokeredRun{
				{ID: "a", Kind: "loom-step", Ended: true},
				{
					ID: "b", OutputFiles: []string{"/w/out.md"}, StrandGUID: "g2", StrandName: "ly-z",
					Result: &shuttleengine.BrokeredResult{
						Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: false},
						Answer: json.RawMessage(`{"k":1}`), RunDir: "/r2", Error: "gate failed",
					},
				},
			},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("List() = %+v; want %+v", got, want)
		}
	})

	t.Run("TheRunStrandRoundTripsThroughTheRunDirectoryAndAnEmptyOneIsNotFound", func(t *testing.T) {
		dir := t.TempDir()
		if _, found, err := strandbroker.ReadRunStrand(dir); found || err != nil {
			t.Fatalf("ReadRunStrand(empty dir) = found %v, err %v; want not found", found, err)
		}
		want := strandbroker.RunStrand{GUID: "g1", Name: "ly-x", RunDir: "/r"}
		if err := strandbroker.WriteRunStrand(dir, want); err != nil {
			t.Fatalf("WriteRunStrand: %v", err)
		}
		got, found, err := strandbroker.ReadRunStrand(dir)
		if err != nil || !found || got != want {
			t.Errorf("ReadRunStrand = %+v, found %v, err %v; want %+v", got, found, err, want)
		}
	})
}
