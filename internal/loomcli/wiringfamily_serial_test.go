// wiringfamily_serial_test.go holds the wiring family's serial test over one pair hub copy.
// Its steps touch process-global state, so they cannot run inside the family's parallel tests.

package loomcli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/spf13/cobra"
)

// TestWiring_SerialSeamsOverAPairHub is serial because its steps set process-global state:
// cobra.EnableTraverseRunHooks, the board skip variable and the strand name.
// The steps share the copy and run in order: the board entry the second writes stays out of the first,
// and the status the last writes stays out of both.
func TestWiring_SerialSeamsOverAPairHub(t *testing.T) {
	tiergate.Require(t, 1)

	hub, pair := wiringPairHub(t)
	const slug = hubforge.TemplatePairSlug

	t.Run("StaleStampReconcilesBeforeACirclingVerbLoads", func(t *testing.T) {
		traverse := cobra.EnableTraverseRunHooks
		cobra.EnableTraverseRunHooks = true
		t.Cleanup(func() { cobra.EnableTraverseRunHooks = traverse })

		const oldKeys = "code_max_bounces: 2\n"
		gitkit.CommitFile(t, hub.BoardDir(), configengine.ConfigFileRel("loom"), oldKeys, "fixture: old loom key")
		localPath := configengine.LocalFile(pair.AnchorPath(), "loom")
		if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
			t.Fatalf("create the local config directory: %v", err)
		}
		if err := os.WriteFile(localPath, []byte(oldKeys), 0o644); err != nil {
			t.Fatalf("write the local loom config: %v", err)
		}
		statusLock := shedrun.StatusLock(pair, shedrun.SelfRunID)
		if err := os.MkdirAll(filepath.Dir(statusLock), 0o755); err != nil {
			t.Fatalf("create the status lock directory: %v", err)
		}
		awaiting := shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: loomshed.NameCodeBouncer}
		if err := state.WriteJSON(shedrun.StatusFile(pair, shedrun.SelfRunID), statusLock, awaiting); err != nil {
			t.Fatalf("seed the run status: %v", err)
		}
		// The verb stats the Code-Bouncer's run directory before it loads the hard cap.
		if err := os.MkdirAll(filepath.Join(loomengine.LoomReviewsDir(pair), "code"), 0o755); err != nil {
			t.Fatalf("create the review run directory: %v", err)
		}

		var outside bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), t.TempDir(), &outside, []string{"circling", "continue"}); code != 1 || !strings.Contains(outside.String(), "not a git repository") {
			t.Errorf("circling continue outside a repository = %d, %s; want 1 and the not-a-git-repository refusal", code, outside.String())
		}

		code, out := wiringRunCLI(t, pair.WorktreePath(), "circling", "continue")
		// No round is escalated, so the verb refuses at the record step, past the strict load the hard cap needs.
		if code != 1 || !strings.Contains(out, "is not escalated") {
			t.Errorf("circling continue = %d, %s; want 1 and the not-escalated refusal", code, out)
		}
		cfg, err := loomengine.LoadConfig(fabricengine.ConfigDirs(pair), "loom")
		if err != nil {
			t.Fatalf("LoadConfig after the verb = %v; want nil", err)
		}
		if got := cfg.Caps(loomengine.PerchCode).Soft; got != 2 {
			t.Errorf("code soft cap = %d; want 2", got)
		}
	})

	t.Run("EntryLabelsAndTheUnfilledFollowupReadTheRunsBoardEntryAtEachCall", func(t *testing.T) {
		t.Setenv("BOARD_SKIP_GIT", "1")
		board, err := boardengine.OpenHub(pair.HubPath)
		if err != nil {
			t.Fatalf("OpenHub() error = %v; want nil", err)
		}
		deps, err := newDecisionDeps(pair, shedrun.RecipeTapestry, "")
		if err != nil {
			t.Fatalf("newDecisionDeps() error = %v; want nil", err)
		}

		got, err := deps.entryLabels()
		if err != nil || got != nil {
			t.Fatalf("entryLabels() with no board entry = %v, %v; want nil labels and no error", got, err)
		}

		want := []string{"bug"}
		if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": "Fix it", "kind": "task", "labels": want}); err != nil {
			t.Fatalf("UpsertTask(%v) error = %v; want nil", want, err)
		}
		if got, err := deps.entryLabels(); err != nil || !slices.Equal(got, want) {
			t.Errorf("entryLabels() = %v, %v; want %v and no error, read from the board at this call", got, err, want)
		}

		unfilled := unfilledFollowup(pair)
		if got, err := unfilled(); err != nil || got != "" {
			t.Errorf("unfilledFollowup() of a bug = %q, %v; want none and no error", got, err)
		}
		if _, err := board.UpsertTask(map[string]any{"slug": slug, "labels": []string{boardengine.LabelResearch}}); err != nil {
			t.Fatalf("UpsertTask(research) error = %v; want nil", err)
		}
		if err := board.SetStatus(slug, nil); err != nil {
			t.Fatalf("SetStatus(nil) error = %v; want nil", err)
		}
		if got, err := unfilled(); err != nil || got != slug+"-decisions" {
			t.Errorf("unfilledFollowup() of a released study = %q, %v; want %q and no error", got, err, slug+"-decisions")
		}
	})

	requireArbiterAcceptIsMarkedAsTheArbiters(t, pair)
	requireLandingHaltRefusesATaskSession(t, pair)
}

// requireArbiterAcceptIsMarkedAsTheArbiters fails the test unless a `circling accept` records the arbiter's mark.
// The call comes from pair's arbiter strand over a held stop at the Code-Bouncer.
// It leaves that decision, the arbiter marker and the awaiting status behind.
func requireArbiterAcceptIsMarkedAsTheArbiters(t *testing.T, pair *lymcwd.Location) {
	t.Helper()
	awaiting := shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: loomshed.NameCodeBouncer}
	writeStatusFixture(t, shedrun.StatusFile(pair, shedrun.SelfRunID), shedrun.StatusLock(pair, shedrun.SelfRunID), awaiting)
	runDir := filepath.Join(loomengine.LoomReviewsDir(pair), "code")
	filekit.Write(t, filepath.Join(runDir, "round-1", "reviewer", "round-1-review.md"), "review\n")
	filekit.Write(t, filepath.Join(runDir, "round-1-escalation.md"), "---\nround: 1\ncause: budget\nunreadable: false\nlive_red: true\n---\n")
	filekit.Write(t, filepath.Join(runDir, "round-1", "judge", "round-1-bouncer-ledger.md"), "---\nround: 1\nledger:\n  - key: alpha\n    status: open\n    rounds: [1]\n    class: design\n    severity: BLOCKING\n---\nprose\n")
	marker := sheddriver.AttemptMarker{Attempt: 1, Deadline: time.Now().Add(time.Hour)}
	if err := sheddriver.WriteAttemptMarker(shedrun.ArbiterMarker(pair, shedrun.SelfRunID), marker); err != nil {
		t.Fatalf("WriteAttemptMarker() = %v; want nil", err)
	}
	t.Setenv(agentname.StrandNameEnv, hubforge.TestShortname+":"+pair.WorktreeName+":arbiter")

	code, out := wiringRunCLI(t, pair.WorktreePath(), "circling", "accept")

	if code != 0 {
		t.Fatalf("circling accept from the run's arbiter = %d, %s; want 0", code, out)
	}
	facts, found, err := shedadapters.ReadEscalationFacts(runDir)
	if err != nil || !found || facts.Decision != shedadapters.CirclingAccept || !facts.ArbiterDecided {
		t.Errorf("ReadEscalationFacts() = %+v, %v, %v; want the accept marked as the arbiter's", facts, found, err)
	}
}

// requireLandingHaltRefusesATaskSession fails the test unless pair's implementer is refused a `circling accept`.
// The run is halted at Finalize after its fix reviews ran out of rounds, and the refused call accepts nothing.
// It leaves the run's status at that halt.
func requireLandingHaltRefusesATaskSession(t *testing.T, pair *lymcwd.Location) {
	t.Helper()
	status := blockedAtFinalize()
	writeStatusFixture(t, shedrun.StatusFile(pair, shedrun.SelfRunID), shedrun.StatusLock(pair, shedrun.SelfRunID), status)
	entry := rowEntry(status.History, status.CurrentProducer)
	attemptsPath := landingshed.FixerAttemptsPath(loomengine.LoomDurableDir(pair), loomshed.NameFinalize)
	if err := os.MkdirAll(filepath.Dir(attemptsPath), 0o755); err != nil {
		t.Fatalf("create the fixer attempts directory: %v", err)
	}
	halted := landingshed.FixerAttempts{Entry: entry, Spent: 1, Halt: "review-capped", ReviewRounds: 2, Findings: []string{"f1 loosens an assertion"}}
	if err := landingshed.WriteFixerAttempts(attemptsPath, halted); err != nil {
		t.Fatalf("WriteFixerAttempts() = %v; want nil", err)
	}
	filekit.Write(t, summaryparser.Path(loomengine.LandingDir(pair)), "# Title\n\nBody.\n")
	t.Setenv("FABRIC_SKIP_PUSH", "1")
	t.Setenv(agentname.StrandNameEnv, hubforge.TestShortname+":"+pair.WorktreeName+":implementer")

	code, out := wiringRunCLI(t, pair.WorktreePath(), "circling", "accept")

	attempts, err := landingshed.ReadFixerAttempts(attemptsPath, entry)
	if err != nil {
		t.Fatalf("ReadFixerAttempts() = %v; want nil", err)
	}
	if code != 1 || attempts.AcceptedHead != "" {
		t.Errorf("circling accept from the run's implementer = %d, accepted head %q, %s; want 1 and nothing accepted", code, attempts.AcceptedHead, out)
	}
	envelope.RequireErr(t, out, "is a task session, and only the run's parent settles this stop; way forward: ask "+hubforge.TestShortname+":orch to run the verb")
}
