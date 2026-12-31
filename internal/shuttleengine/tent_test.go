// tent_test.go covers the starts refused where no tent starts, and what a run in a tent writes and is asked for.

package shuttleengine

import (
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// tentFakeEngine is a resumeSignalsEngine that can load skills and whose sessions can run in a tent.
// inTent is the session that did.
type tentFakeEngine struct {
	*resumeSignalsEngine
	SkillLoader
	inTent string
}

func (e *tentFakeEngine) StartedInTent(sessionID string) (bool, error) {
	return sessionID == e.inTent, nil
}

func TestRunnerStart_StartsNoAgentTheSwitchNamesWhereNoTentStarts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const conversation = "11111111-2222-3333-4444-555555555555"
	// A spec that names a config role starts only with a skill list for it.
	agentsConfig, err := agentconfig.Load(configengine.Dirs{Anchor: t.TempDir()})
	if err != nil {
		t.Fatalf("agentconfig.Load() error = %v", err)
	}
	reviewers := []agentconfig.Role{agentconfig.RoleBurler}
	tests := []struct {
		name    string
		agents  []agentconfig.Role
		spec    Spec
		wantErr string
		// wantRefused is whether the error matches ErrTentRefused.
		wantRefused bool
		// wantWhy is in the reason that an agent started outside is listed with, once the switch names agentsLater.
		agentsLater []agentconfig.Role
		wantWhy     string
	}{
		{name: "AnEmptySwitchStartsOutside", spec: Spec{TentKind: agentconfig.RoleBurler}, wantWhy: "does not name its kind"},
		{name: "AKindNotNamedStartsOutside", agents: reviewers, spec: Spec{ConfigRole: agentconfig.RoleDarn}, agentsLater: reviewers, wantWhy: "does not name its kind"},
		{name: "ASwitchTurnedOnLaterLeavesTheAgentOutside", spec: Spec{TentKind: agentconfig.RoleBurler}, agentsLater: reviewers, wantWhy: "started before"},
		{name: "ASessionOfNoRoleStartsOutside", agents: reviewers, wantWhy: "names no kind"},
		{name: "ANamedKindIsRefused", agents: reviewers, spec: Spec{TentKind: agentconfig.RoleBurler}, wantErr: `takes "burler" off`, wantRefused: true},
		{name: "AConversationOfATentIsNotResumedOutside", spec: Spec{TentKind: agentconfig.RoleBurler, ResumeSessionID: conversation}, wantErr: "began in a tent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
			fake := newResumeTestEngine()
			readyStart(reed, fake.fakeEngine)
			config := fastConfig
			config.TentAgents, config.Agents = tt.agents, agentsConfig
			engine := &tentFakeEngine{resumeSignalsEngine: &resumeSignalsEngine{fake}, SkillLoader: &skillFakeEngine{}, inTent: conversation}
			fx := newFixture(t, reed, engine, withConfig(config))
			spec := tt.spec
			spec.Prompt, spec.OutputFiles, spec.SkipSkillLoadTurn = "x", []string{"out/a.md"}, true

			_, err := fx.Runner.Start(spec)

			switch {
			case tt.wantErr == "":
				if err != nil || fake.PrepareCalls[0].Spec.InTent {
					t.Errorf("Start() = %v; want a launch outside a tent", err)
				}
			case err == nil || !strings.Contains(err.Error(), tt.wantErr) || len(fake.PrepareCalls) != 0:
				t.Errorf("Start() = %v after %d launches; want an error that holds %q and none", err, len(fake.PrepareCalls), tt.wantErr)
			case errors.Is(err, ErrTentRefused) != tt.wantRefused:
				t.Errorf("Start() = %v matches ErrTentRefused: %v; want %v", err, !tt.wantRefused, tt.wantRefused)
			}

			later := fx.Runner.cfg
			later.TentAgents = tt.agentsLater
			outside, recorded, err := ReadOutsideAgents(later, fx.Anchor, func(agentconfig.Role) bool { return true })
			if err != nil || len(outside) > 1 || (len(outside) == 1) != (tt.wantErr == "") {
				t.Fatalf("ReadOutsideAgents() = %+v, %v; want the agent when it started, and none otherwise", outside, err)
			}
			if slices.Contains(recorded, "strand-1") != (tt.wantErr == "") {
				t.Errorf("ReadOutsideAgents() recorded %q; want the started strand when it started, and none otherwise", recorded)
			}
			if tt.wantErr == "" && (outside[0].StrandGUID != "strand-1" || !strings.Contains(outside[0].Why, tt.wantWhy)) {
				t.Errorf("ReadOutsideAgents() = %+v; want the started strand with a reason that holds %q", outside, tt.wantWhy)
			}
		})
	}
}

func TestTentAgentOf_WritesInTheOutputsFoldersAndTheTentFoldersOnceEach(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	out, plan := filepath.Join("records", "out"), filepath.Join("records", "plan")
	got := TentAgentOf(Spec{
		ConfigRole:  agentconfig.RoleBurler,
		OutputFiles: []string{filepath.Join(out, "a.md"), filepath.Join(out, "b.md")},
		TentFolders: []string{plan, out},
	}, "claude")

	want := TentAgent{Engine: "claude", Kind: agentconfig.RoleBurler, Writable: []string{out, plan}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("TentAgentOf() = %+v; want %+v", got, want)
	}
}

func TestRunSessionIDs_ARunInATentCannotNameAnotherRunsSessionAsItsOwn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const launched, anothers, cleared = "11111111-2222-3333-4444-555555555555", "66666666-7777-8888-9999-000000000000", "77777777-7777-8888-9999-000000000000"
	engine := &resumeSignalsEngine{newResumeTestEngine()}
	fx := newFixture(t, &fakeReed{}, engine, withConfig(fastConfig))
	runDir := filepath.Join(fx.RunRoot, "run-old")
	seedPredecessor(t, fx, RunState{RunID: "run-other", SessionID: anothers}, "")
	seedPredecessor(t, fx, RunState{RunID: "run-old", SessionID: launched, InTent: true, Workdir: fx.Anchor, PromptPath: filepath.Join(runDir, promptFileName)},
		"END@2026-11-23T08:00:00Z|"+launched+"\nEND@2026-11-23T08:10:00Z|"+cleared+"\nEND@2026-11-23T08:20:00Z|"+anothers+"\n")

	recorded, named, workdir := RunSessionIDs(engine, runDir)

	if !slices.Equal(recorded, []string{launched}) || !slices.Equal(named, []string{cleared}) || workdir != fx.Anchor {
		t.Errorf("RunSessionIDs() = %q, %q, %q; want %q, %q and %q", recorded, named, workdir, launched, cleared, fx.Anchor)
	}
}
