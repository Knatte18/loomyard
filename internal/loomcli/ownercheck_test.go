// ownercheck_test.go pins the owner refusal of `lym loom start` and `lym loom resume` over a fake owner verdict.

package loomcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestStartAndResume_RefuseARunOwnedElsewhere drives both verbs over a receiver with a fake ownerOf.
// An owner elsewhere refuses before the bootstrap lock is taken.
// That refusal names the kind owned_elsewhere, the owner and `lym adopt`.
// A verdict error refuses naming its cause and the re-run.
// A run owned here goes on.
// An absent status file never calls the seam.
func TestStartAndResume_RefuseARunOwnedElsewhere(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	_, parkedVerdict := runfsm.Judge(runfsm.Records{BattenFound: true, BattenStarted: true, ParkedAt: "Ahead-Await"}, runfsm.Inputs{}, runfsm.Aside{})
	tests := []struct {
		name         string
		statusExists bool
		verdict      ownerVerdict
		verdictErr   error
		// act is the act rule's answer a fake runVerdict gives, and nil leaves the seam unset.
		act *runfsm.Verdict
		// resumeParked is the receiver's --resume-parked state.
		resumeParked bool
		// wantAside is the aside the fake runVerdict must be given, and nil checks none.
		wantAside *runfsm.Aside
		wantCalls int
		// wantKind is the refusal's kind, empty when the verb must go on past the owner check.
		wantKind string
		// wantMessage lists substrings of the refusal's error.
		wantMessage []string
	}{
		{
			name:         "OwnedElsewhereRefusesBeforeTheBootstrapLock",
			statusExists: true,
			verdict:      ownerVerdict{Owner: "there", AdoptSubject: "beam", Elsewhere: true},
			wantCalls:    1,
			wantKind:     shedrun.StartOwnedElsewhereKind,
			wantMessage:  []string{`"there"`, "lym adopt beam"},
		},
		{
			name:         "AdoptSubjectRootNamesRoot",
			statusExists: true,
			verdict:      ownerVerdict{Owner: "there", AdoptSubject: "root", Elsewhere: true},
			wantCalls:    1,
			wantKind:     shedrun.StartOwnedElsewhereKind,
			wantMessage:  []string{`"there"`, "lym adopt root"},
		},
		{
			name:         "NoAdoptSubjectNamesTheSlug",
			statusExists: true,
			verdict:      ownerVerdict{Owner: "there", Elsewhere: true},
			wantCalls:    1,
			wantKind:     shedrun.StartOwnedElsewhereKind,
			wantMessage:  []string{`"there"`, "lym adopt pair"},
		},
		{
			name:         "VerdictErrorRefusesNamingTheRerun",
			statusExists: true,
			verdictErr:   errors.New("origin reconcile exploded"),
			wantCalls:    1,
			wantMessage:  []string{"origin reconcile exploded", `run "lym loom %s" again`},
		},
		{
			name:         "OwnedHereGoesOn",
			statusExists: true,
			wantCalls:    1,
		},
		{
			name:         "OwnedHereButCancellingRefusesWithTheCancelsWayForward",
			statusExists: true,
			act:          &runfsm.Verdict{Answer: runfsm.AnswerWait, Reason: runfsm.ReasonCancelling, State: runfsm.Cancelling, CancelMachine: "there"},
			wantCalls:    1,
			wantMessage:  []string{"a cancel started on machine there has not finished", "lym batten cancel pair"},
		},
		{
			name:         "PlainReceiverSetsOnlyTheShedPauseAside",
			statusExists: true,
			act:          &runfsm.Verdict{Answer: runfsm.AnswerAct},
			wantAside:    &runfsm.Aside{ShedPause: true, Park: false},
			wantCalls:    1,
		},
		{
			name:         "ResumeParkedReceiverSetsTheParkAsideToo",
			statusExists: true,
			act:          &runfsm.Verdict{Answer: runfsm.AnswerAct},
			resumeParked: true,
			wantAside:    &runfsm.Aside{ShedPause: true, Park: true},
			wantCalls:    1,
		},
		{
			name:         "ParkedRunRefusesWithTheParkedWayForward",
			statusExists: true,
			act:          &parkedVerdict,
			wantCalls:    1,
			wantMessage: []string{
				`run "pair" cannot act: the run is parked at Ahead-Await until its dependencies land`,
				"way forward: wait for the owner machine's dobby to resume it once its dependencies land",
				"`lym loom goto --to <row>`",
				"`lym batten cancel pair`",
			},
		},
		{
			name: "AbsentStatusFileNeverCallsTheSeam",
		},
	}
	verbs := map[string]func(c *loomCLI) *cobra.Command{
		"start":  (*loomCLI).startCmd,
		"resume": (*loomCLI).resumeCmd,
	}
	for verb, build := range verbs {
		for _, tt := range tests {
			t.Run(verb+"/"+tt.name, func(t *testing.T) {
				t.Parallel()

				c, _ := newTestSpawnAndWaitReceiver(t, &fakeDriverStarter{}, &fakeDriverPaneProbeFull{strandsFn: noStrands})
				calls := 0
				c.ownerOf = func(*lymcwd.Location, string) (ownerVerdict, error) {
					calls++
					return tt.verdict, tt.verdictErr
				}
				c.resumeParked = tt.resumeParked
				var gotAside runfsm.Aside
				if tt.act != nil {
					c.runVerdict = func(_ *lymcwd.Location, _ string, aside runfsm.Aside) (runfsm.Verdict, error) {
						gotAside = aside
						return *tt.act, nil
					}
				}
				if tt.statusExists {
					if err := state.WriteJSON(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: shedengine.StateDone}); err != nil {
						t.Fatalf("write status: %v", err)
					}
				}

				ctx, _ := clihelp.NewExitContext(context.Background())
				var out bytes.Buffer
				cmd := build(c)
				cmd.SetContext(ctx)
				cmd.SetOut(&out)
				_ = cmd.RunE(cmd, nil)

				if calls != tt.wantCalls {
					t.Errorf("%s called ownerOf %d times; want %d", verb, calls, tt.wantCalls)
				}
				if tt.wantAside != nil && gotAside != *tt.wantAside {
					t.Errorf("%s gave runVerdict the aside %+v; want %+v", verb, gotAside, *tt.wantAside)
				}
				var envelope struct {
					Error string `json:"error"`
					Kind  string `json:"kind"`
					Owner string `json:"owner"`
				}
				if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
					t.Fatalf("decode envelope %q: %v", out.String(), err)
				}
				if tt.wantKind != "" && envelope.Kind != tt.wantKind {
					t.Errorf("%s refusal kind = %q; want %q; envelope %s", verb, envelope.Kind, tt.wantKind, out.String())
				}
				if tt.wantKind == "" && envelope.Kind == shedrun.StartOwnedElsewhereKind {
					t.Errorf("%s refused as owned elsewhere; want it to go past the owner check; envelope %s", verb, out.String())
				}
				if tt.wantKind == shedrun.StartOwnedElsewhereKind && envelope.Owner != tt.verdict.Owner {
					t.Errorf("%s refusal owner = %q; want %q", verb, envelope.Owner, tt.verdict.Owner)
				}
				for _, want := range tt.wantMessage {
					want = strings.ReplaceAll(want, "%s", verb)
					if !strings.Contains(envelope.Error, want) {
						t.Errorf("%s refusal error = %q; want it to carry %q", verb, envelope.Error, want)
					}
				}
				refused := len(tt.wantMessage) > 0
				if _, err := os.Stat(loomengine.LoomBootstrapLock(c.location)); refused && err == nil {
					t.Errorf("%s took the bootstrap lock before refusing", verb)
				}
			})
		}
	}
}
