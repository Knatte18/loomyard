// manifest_test.go covers the launch manifest record, its comparison and the copy a launch keeps.

package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestManifest_Record(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	delivered := ManifestItem{Channel: ChannelSkillLoad, Key: "prose", Delivery: DeliveryDelivered}
	native := ManifestItem{Channel: ChannelInstructionSource, Key: "/u/rules.md", Delivery: DeliveryNative, Detail: "12 bytes"}
	omitted := ManifestItem{Channel: ChannelPluginContext, Key: "p@m/run.sh", Delivery: DeliveryOmitted, Reason: "exit status 3"}
	written := Manifest{Engine: "claude", Role: "reviewer", PromptEngine: "claude", Items: []ManifestItem{delivered, native, omitted}}

	// roundTrip writes m into a fresh run directory and reads it back.
	roundTrip := func(t *testing.T, m Manifest) Manifest {
		t.Helper()
		runDir := t.TempDir()
		if err := WriteManifest(runDir, m); err != nil {
			t.Fatalf("WriteManifest() error: %v", err)
		}
		got, found, err := ReadManifest(runDir)
		if err != nil || !found {
			t.Fatalf("ReadManifest() = found %v, error %v; want the written record", found, err)
		}
		return got
	}

	tests := []struct {
		name  string
		check func(t *testing.T)
	}{
		{"RoundTrip_VerdictHoldsTheOmittedItems", func(t *testing.T) {
			want := written
			want.Verdict = []ManifestItem{omitted}
			if got := roundTrip(t, written); !reflect.DeepEqual(got, want) {
				t.Errorf("ReadManifest() = %+v; want %+v", got, want)
			}
		}},
		{"NothingOmitted_EmptyVerdict", func(t *testing.T) {
			got := roundTrip(t, Manifest{Engine: "claude", Items: []ManifestItem{delivered}})
			if len(got.Verdict) != 0 {
				t.Errorf("Verdict = %+v; want it empty", got.Verdict)
			}
		}},
		{"UnknownKeyStillReads", func(t *testing.T) {
			runDir := t.TempDir()
			record := `{"engine":"codex","role":"writer","later":{"key":1},"items":[{"channel":"guard","key":"row","delivery":"delivered","extra":true}]}`
			if err := os.WriteFile(filepath.Join(runDir, ManifestFileName), []byte(record), 0o644); err != nil {
				t.Fatalf("write record: %v", err)
			}
			want := Manifest{Engine: "codex", Role: "writer", Items: []ManifestItem{{Channel: ChannelGuard, Key: "row", Delivery: DeliveryDelivered}}}
			got, found, err := ReadManifest(runDir)
			if err != nil || !found || !reflect.DeepEqual(got, want) {
				t.Errorf("ReadManifest() = %+v, found %v, error %v; want %+v", got, found, err, want)
			}
		}},
		{"AbsentReadsNotFound", func(t *testing.T) {
			if _, found, err := ReadManifest(t.TempDir()); err != nil || found {
				t.Errorf("ReadManifest() = found %v, error %v; want not found", found, err)
			}
		}},
		{"Omitted", func(t *testing.T) {
			if got, want := written.Omitted(), []ManifestItem{omitted}; !reflect.DeepEqual(got, want) {
				t.Errorf("Omitted() = %+v; want %+v", got, want)
			}
		}},
		{"MissingItems", func(t *testing.T) {
			absent := ManifestItem{Channel: ChannelNotice, Key: "deny", Delivery: DeliveryDelivered}
			from := Manifest{Items: []ManifestItem{
				absent,
				delivered,
				native,
				{Channel: ChannelStandingPassage, Key: "one-engine", Engine: "claude", Delivery: DeliveryDelivered},
				{Channel: ChannelSettings, Key: "sandbox", Delivery: DeliveryDelivered},
			}}
			in := Manifest{Items: []ManifestItem{
				{Channel: ChannelSkillLoad, Key: "prose", Delivery: DeliveryOmitted},
				{Channel: ChannelInstructionSource, Key: "/u/rules.md", Delivery: DeliveryDelivered},
				// The same key on another channel does not stand for the absent item.
				{Channel: ChannelGuard, Key: "deny", Delivery: DeliveryDelivered},
			}}
			if got, want := MissingItems(from, in), []ManifestItem{absent}; !reflect.DeepEqual(got, want) {
				t.Errorf("MissingItems() = %+v; want %+v", got, want)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.check(t)
		})
	}
}

// It is not parallel: logcapture redirects the process-global logger.
func TestRunner_Start_KeepsTheManifestCopy(t *testing.T) {
	tiergate.Require(t, 0)

	want := Manifest{Engine: "fake", Role: "reviewer", PromptEngine: "claude", Items: []ManifestItem{{Channel: ChannelSkillLoad, Key: "prose", Delivery: DeliveryDelivered}}}
	writeRecord := func(t *testing.T, runDir string) {
		if err := WriteManifest(runDir, want); err != nil {
			t.Errorf("WriteManifest() error: %v", err)
		}
	}
	tests := []struct {
		name string
		// prepare is what the engine's Prepare leaves in the run directory.
		prepare func(t *testing.T, runDir string)
		// blocked puts a regular file where the copies' directory belongs.
		blocked bool
		// strandErr fails the strand's registration, so the start fails after Prepare.
		strandErr error
		wantCopy  bool
		// wantWarn is a fragment the warning must carry beside the failing path's file name; empty for no warning.
		wantWarn     string
		wantWarnPath string
	}{
		{name: "the copy outlives the run directory", prepare: writeRecord, wantCopy: true},
		{name: "no record leaves no copies directory", prepare: func(*testing.T, string) {}},
		{name: "a failed start keeps no copy", prepare: writeRecord, strandErr: errors.New("no pane")},
		{name: "a failed copy write does not fail the run", prepare: writeRecord, blocked: true, wantWarn: "remove whatever blocks", wantWarnPath: manifestsDirName},
		{
			name: "an unreadable record does not fail the run",
			prepare: func(t *testing.T, runDir string) {
				if err := os.WriteFile(filepath.Join(runDir, ManifestFileName), []byte("{not json"), 0o644); err != nil {
					t.Errorf("write corrupt record: %v", err)
				}
			},
			wantWarn: "fix the engine's shuttleengine.WriteManifest call", wantWarnPath: ManifestFileName,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}, AddStrandErr: tt.strandErr}
			engine := readyAgentEngine()
			fx := newFixture(t, reed, engine, withConfig(fastConfig))
			readyStart(reed, engine)
			copiesPath := filepath.Join(fx.RunRoot, manifestsDirName)
			if tt.blocked {
				if err := os.MkdirAll(fx.RunRoot, 0o755); err != nil {
					t.Fatalf("mkdir run root: %v", err)
				}
				touchOutputFile(t, copiesPath)
			}
			engine.PrepareHook = func(runDir string) {
				tt.prepare(t, runDir)
				// The turn end and the output file make the first Wait tick classify the run done.
				if err := os.WriteFile(filepath.Join(runDir, eventsFileName), []byte("STOP:done\n"), 0o644); err != nil {
					t.Errorf("seed events: %v", err)
				}
				touchOutputFile(t, filepath.Join(fx.Worktree, "out.md"))
			}

			buf := logcapture.CaptureVerbose(t)
			run, err := fx.Runner.Start(Spec{Prompt: "x", OutputFiles: []string{"out.md"}, Role: "reviewer"})
			if tt.strandErr != nil {
				if !errors.Is(err, tt.strandErr) {
					t.Errorf("Start() error = %v; want %v", err, tt.strandErr)
				}
				if _, err := os.Stat(copiesPath); !os.IsNotExist(err) {
					t.Errorf("stat %s error = %v; want no copies directory", copiesPath, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Start() error: %v", err)
			}
			result, err := run.Wait()
			if err != nil || result.Outcome != OutcomeDone {
				t.Fatalf("Wait() = %q, %v; want done", result.Outcome, err)
			}
			if _, err := os.Stat(run.RunDir()); !os.IsNotExist(err) {
				t.Errorf("run directory stat error = %v; want it removed", err)
			}

			copyPath := filepath.Join(copiesPath, run.state.RunID+".json")
			got, found, err := state.ReadJSON[Manifest](copyPath, copyPath+".lock")
			switch {
			case tt.wantCopy:
				if err != nil || !found || !reflect.DeepEqual(got, want) {
					t.Errorf("manifest copy = %+v, found %v, error %v; want %+v", got, found, err, want)
				}
			case tt.blocked:
				if info, err := os.Stat(copiesPath); err != nil || info.IsDir() {
					t.Errorf("stat %s = %v, %v; want the blocking file left alone", copiesPath, info, err)
				}
			default:
				if _, err := os.Stat(copiesPath); !os.IsNotExist(err) {
					t.Errorf("stat %s error = %v; want no copies directory", copiesPath, err)
				}
			}

			logged := buf.String()
			if tt.wantWarn == "" {
				if strings.Contains(logged, "launch manifest") {
					t.Errorf("log = %q; want no manifest warning", logged)
				}
				return
			}
			for _, fragment := range []string{tt.wantWarn, tt.wantWarnPath} {
				if !strings.Contains(logged, fragment) {
					t.Errorf("log = %q; want it to contain %q", logged, fragment)
				}
			}
		})
	}
}
