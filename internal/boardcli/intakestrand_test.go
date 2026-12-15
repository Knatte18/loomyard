// intakestrand_test.go covers the intake verbs run from the intake agent's strand.
// It pins the listing they are bounded to and the trust verdicts each read writes into the intake record.
// It pins that an issue an outsider wrote to stays open and off the board.
// The record is written by the intake agent's own start.
// That start runs over a real shuttle runner with the shuttlefake kit's engine and reed.
// GitHub is the fake inbox.

package boardcli

import (
	"bytes"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// testShuttleEngine is the engine name the test runner registers its fake engine under.
// The seeded stencils hold a copy for that name.
const testShuttleEngine = "claude"

// newTestShuttle returns the intake agent's shuttle over a real runner driven by the shuttlefake kit's engine and reed.
func newTestShuttle(t *testing.T) *intakeagent.Shuttle {
	t.Helper()
	dir := t.TempDir()
	reed := &shuttlefake.Reed{Shortname: "ly"}
	engines := shuttleengine.NewEngineSet(testShuttleEngine, map[string]shuttleengine.Engine{testShuttleEngine: &shuttlefake.Engine{}})
	runner := shuttleengine.NewRunner(reed, engines, dir, dir,
		shuttleengine.Config{RunDir: t.TempDir(), RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)})
	return intakeagent.NewShuttle(runner, reed)
}

// newIntakeStrand starts the intake agent's record over issues, all trusted at the start.
// It returns the caller for the strand the start named with the record's directory.
func newIntakeStrand(t *testing.T, issues ...int) (intakeCaller, string) {
	t.Helper()
	stencils := filepath.Join(t.TempDir(), "stencils")
	stencilkit.SeedInto(t, stencils)
	beamDir := t.TempDir()
	recordPath := filepath.Join(beamDir, "intake.json")
	var listing []intakeagent.ListedIssue
	for _, number := range issues {
		listing = append(listing, intakeagent.ListedIssue{Number: number})
	}
	record, err := intakeagent.Start(newTestShuttle(t), intakeagent.StartRequest{
		RecordPath: recordPath, ReportDir: filepath.Join(beamDir, "intake"), StencilsDir: stencils,
		Model:   shuttleengine.ModelChoice{Engine: testShuttleEngine, Model: "sonnet"},
		Starter: "operator", Issues: listing, Now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("start the intake record: %v", err)
	}
	return intakeCaller{strandName: record.AgentName, recordPath: recordPath}, beamDir
}

// newStrandBoard returns a board that writes as the intake strand of caller, judged against its record.
func newStrandBoard(t *testing.T, caller intakeCaller) *boardengine.Board {
	t.Helper()
	cfg := boardengine.Config{
		Path: t.TempDir(), Readme: "Home.md", DesignPrefix: "proposal-",
		Types: []boardengine.Label{{Name: "bug"}, {Name: "enhancement"}}, Labels: []boardengine.Label{{Name: "undecided"}}, SkipGit: true,
		StrandName:    caller.strandName,
		IntakeListing: intakeagent.BoardListing(caller.recordPath),
	}
	return boardengine.New(cfg)
}

// verdicts reads the trust verdicts the intake record of caller holds.
func verdicts(t *testing.T, caller intakeCaller) map[int]bool {
	t.Helper()
	record, _, err := intakeagent.ReadRecord(caller.recordPath)
	if err != nil {
		t.Fatalf("read the intake record: %v", err)
	}
	return record.Untrusted()
}

// TestIntakeList_FromTheStrandShowsOnlyItsListingOnceVerdictsAreRecorded pins the strand's list.
// It prints only the listed issues and records each one's verdict.
// An issue an outsider wrote to prints its number alone, as waiting.
// With a record it cannot write it prints no issue text at all, and an import writes nothing.
func TestIntakeList_FromTheStrandShowsOnlyItsListingOnceVerdictsAreRecorded(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	inboxIssues := []fakeIssue{
		{number: 1, state: "open", thread: []string{"Mine."}},
		{number: 2, state: "open", labels: []string{"bug"}, thread: []string{"Theirs."}, threadAuthors: []string{"stranger"}},
		{number: 3, state: "open"},
	}

	t.Run("WritableRecord", func(t *testing.T) {
		t.Parallel()
		inbox := newFakeInbox(t, inboxIssues...)
		caller, _ := newIntakeStrand(t, 1, 2)
		b, _ := newIntakeBoard(t)

		var out bytes.Buffer
		code := intakeList(&out, b, inbox.repo, true, caller)
		printed := out.String()
		envelope := decodeEnvelope(t, &out)

		if code != 0 {
			t.Fatalf("exit %d: %v", code, envelope)
		}
		if got := issueNumbers(envelope); !reflect.DeepEqual(got, []float64{1}) {
			t.Errorf("listed issues = %v; want [1]", got)
		}
		if got := envelope["waiting"]; !reflect.DeepEqual(got, []any{2.0}) {
			t.Errorf("waiting issues = %v; want [2]", got)
		}
		for _, text := range []string{"Issue 2", "Body 2.", "Theirs."} {
			if strings.Contains(printed, text) {
				t.Errorf("output %q holds %q; want no text of the waiting issue", printed, text)
			}
		}
		if got, want := verdicts(t, caller), map[int]bool{1: false, 2: true}; !reflect.DeepEqual(got, want) {
			t.Errorf("recorded verdicts = %v; want %v", got, want)
		}
	})

	t.Run("UnwritableRecord", func(t *testing.T) {
		t.Parallel()
		inbox := newFakeInbox(t, inboxIssues...)
		caller, beamDir := newIntakeStrand(t, 1, 2)
		permkit.Chmod(t, beamDir, 0o555)
		b, _ := newIntakeBoard(t)

		var out bytes.Buffer
		code := intakeList(&out, b, inbox.repo, true, caller)

		if code == 0 {
			t.Fatalf("exit 0: %s; want a refusal", out.String())
		}
		for _, text := range []string{"Body 1.", "Body 2.", "Mine.", "Theirs.", `"issues"`} {
			if strings.Contains(out.String(), text) {
				t.Errorf("output %q holds %q; want no issue text", out.String(), text)
			}
		}

		strandBoard := newStrandBoard(t, caller)
		code, envelope := runHandler(t, func(out *bytes.Buffer) int {
			return intakeImport(out, strandBoard, inbox.repo, `{"issue":2,"slug":"theirs"}`, caller)
		})

		if code == 0 {
			t.Fatalf("import exit 0: %v; want a refusal", envelope)
		}
		if _, found, err := strandBoard.GetTask("theirs"); err != nil || found {
			t.Errorf("GetTask(theirs) = %v, %v; want no entry written", found, err)
		}
		if len(inbox.mutations()) != 0 {
			t.Errorf("GitHub mutations %v; want none", inbox.mutations())
		}
	})
}

// issueNumbers returns the number of each issue a list envelope prints.
func issueNumbers(envelope map[string]any) []float64 {
	var numbers []float64
	issues, _ := envelope["issues"].([]any)
	for _, issue := range issues {
		numbers = append(numbers, issue.(map[string]any)["number"].(float64))
	}
	return numbers
}

// TestIntakeImport_FromTheStrand pins the strand's import and close.
// Both are refused for an issue an outsider commented on after the listing, and the record takes the verdict.
// The strand cannot vet the issue itself.
// An issue outside the listing is refused before GitHub is read, as a close of one is.
func TestIntakeImport_FromTheStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("OutsiderCommentAfterTheListingLeavesTheIssueWaiting", func(t *testing.T) {
		t.Parallel()
		for name, run := range map[string]func(out *bytes.Buffer, b *boardengine.Board, inbox *fakeInbox, caller intakeCaller) int{
			"import": func(out *bytes.Buffer, b *boardengine.Board, inbox *fakeInbox, caller intakeCaller) int {
				return intakeImport(out, b, inbox.repo, `{"issue":1,"slug":"late-finding"}`, caller)
			},
			"vetted import": func(out *bytes.Buffer, b *boardengine.Board, inbox *fakeInbox, caller intakeCaller) int {
				return intakeImport(out, b, inbox.repo, `{"issue":1,"slug":"late-finding","vetted_comments":1}`, caller)
			},
			"close": func(out *bytes.Buffer, b *boardengine.Board, inbox *fakeInbox, caller intakeCaller) int {
				return intakeClose(out, b, inbox.repo, `{"issue":1,"reason":"Noise."}`, caller)
			},
		} {
			inbox := newFakeInbox(t, fakeIssue{number: 1, state: "open", labels: []string{"bug"}, thread: []string{"Late."}, threadAuthors: []string{"stranger"}})
			caller, _ := newIntakeStrand(t, 1)
			b := newStrandBoard(t, caller)

			code, envelope := runHandler(t, func(out *bytes.Buffer) int { return run(out, b, inbox, caller) })

			if msg, _ := envelope["error"].(string); code == 0 || !strings.Contains(msg, "report it `waiting`") {
				t.Errorf("%s: exit %d, %v; want a refusal that has the issue reported waiting", name, code, envelope)
			}
			if _, found, err := b.GetTask("late-finding"); err != nil || found {
				t.Errorf("%s: GetTask(late-finding) = %v, %v; want no entry written", name, found, err)
			}
			if got := inbox.mutations(); len(got) != 0 {
				t.Errorf("%s: GitHub mutations %v; want none", name, got)
			}
			if got := verdicts(t, caller); !got[1] {
				t.Errorf("%s: recorded verdicts = %v; want issue 1 untrusted", name, got)
			}
		}
	})

	t.Run("OutsideTheListing", func(t *testing.T) {
		t.Parallel()
		inbox := newFakeInbox(t, fakeIssue{number: 1, state: "open", labels: []string{"bug"}}, fakeIssue{number: 3, state: "open", labels: []string{"bug"}})
		caller, _ := newIntakeStrand(t, 1)
		b := newStrandBoard(t, caller)

		for name, run := range map[string]func(out *bytes.Buffer) int{
			"import": func(out *bytes.Buffer) int {
				return intakeImport(out, b, inbox.repo, `{"issue":3,"slug":"stray"}`, caller)
			},
			"close": func(out *bytes.Buffer) int {
				return intakeClose(out, b, inbox.repo, `{"issue":3,"reason":"Noise."}`, caller)
			},
		} {
			code, envelope := runHandler(t, run)
			if msg, _ := envelope["error"].(string); code == 0 || !strings.Contains(msg, "#1") || !strings.Contains(msg, "way forward") {
				t.Errorf("%s of issue 3: exit %d, %v; want a refusal naming the listing and its way forward", name, code, envelope)
			}
		}
		if len(inbox.perIssueGets) != 0 || len(inbox.mutations()) != 0 {
			t.Errorf("GitHub reads %v and mutations %v; want none", inbox.perIssueGets, inbox.mutations())
		}
	})
}
