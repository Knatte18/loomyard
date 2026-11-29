// verifyfixer_test.go exercises the cold verify-gate fixer's spawn-or-attach and bounded wait.
// It runs over the recover-batch fixture, with a real *shuttleengine.Runner and a fake Clock.
// The Runner drives the shuttlefake Reed and Engine.

package websterengine_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedtransient"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// noAuditEngines is a websterengine.AuditEngines whose one engine has no fork audit.
// Its engine sits in a struct that embeds only shuttleengine.Engine, which hides every capability beyond it.
type noAuditEngines struct {
	engine shuttleengine.Engine
}

func (n noAuditEngines) Lookup(string) (shuttleengine.Engine, error) {
	return struct{ shuttleengine.Engine }{n.engine}, nil
}

func (noAuditEngines) DefaultName() string { return shuttlefake.EngineName }

func (noAuditEngines) EngineName(choice shuttleengine.ModelChoice) string {
	if choice.Engine == "" {
		return shuttlefake.EngineName
	}
	return choice.Engine
}

// newFixVerifyFixture returns the recover-batch fixture with a scratch dir, and the FixVerifyDeps over its seams.
// When withReport is set, it also writes a verify-gate report routed to the cold fixer.
func newFixVerifyFixture(t *testing.T, withReport bool) (*recoverFixture, websterengine.FixVerifyDeps) {
	t.Helper()
	fx := newRecoverFixture(t)
	fx.Deps.Geom.ScratchDir = t.TempDir()
	if withReport {
		report := websterengine.VerifyGateReport{Attempt: 2, Cap: 2, Fixer: websterengine.FixerCold}
		if err := websterengine.WriteVerifyGateReport(websterengine.VerifyGateReportPath(fx.ReportsDir), report); err != nil {
			t.Fatalf("WriteVerifyGateReport() = %v", err)
		}
	}
	return fx, websterengine.FixVerifyDeps{
		Starter:    fx.Deps.Starter,
		Roles:      fx.Deps.Roles,
		Config:     fx.Deps.Config,
		Engines:    fx.Deps.Engines,
		Reed:       fx.Deps.Reed,
		Stopper:    fx.Deps.Stopper,
		ShuttleCfg: fx.Deps.ShuttleCfg,
		Geom:       fx.Deps.Geom,
		Gate:       testGateConfig(),
	}
}

// TestFixVerifySpawnOrAttach pins the refusal without a report and the spawn's spec and record.
// It also pins the attach to a running fixer and the fresh spawn after a terminal one.
func TestFixVerifySpawnOrAttach(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("no verify-gate report refuses and spawns nothing", func(t *testing.T) {
		t.Parallel()
		fx, deps := newFixVerifyFixture(t, false)
		st := &websterengine.State{}
		_, spawned, err := websterengine.FixVerifySpawnOrAttach(deps, st, &recoverFakeClock{now: time.Unix(0, 0)})
		if err == nil || !strings.Contains(err.Error(), "way forward: run `lym webster fix-verify` only when") {
			t.Fatalf("FixVerifySpawnOrAttach() error = %v; want the no-report refusal with its way forward", err)
		}
		if spawned || len(fx.Reed.AddedSpecs) != 0 || len(st.VerifyFixers) != 0 {
			t.Errorf("spawned = %v, AddStrand calls = %d, records = %d; want no spawn and no record", spawned, len(fx.Reed.AddedSpecs), len(st.VerifyFixers))
		}
	})

	t.Run("a refusal before the spawn names its way forward and spawns nothing", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			arrange  func(deps *websterengine.FixVerifyDeps)
			wantText []string
		}{
			{
				name: "no resolved model-spec for the recovery role",
				arrange: func(deps *websterengine.FixVerifyDeps) {
					deps.Roles = map[websterengine.Role]shuttleengine.ModelChoice{}
				},
				wantText: []string{"no resolved model-spec", "way forward: set webster.recovery in webster.yaml"},
			},
			{
				name: "recovery engine cannot audit forks",
				arrange: func(deps *websterengine.FixVerifyDeps) {
					deps.Engines = noAuditEngines{engine: &shuttlefake.Engine{}}
				},
				wantText: []string{"cannot audit forks", "way forward: set webster.recovery in webster.yaml"},
			},
			{
				name: "gate config with no webster-fix key",
				arrange: func(deps *websterengine.FixVerifyDeps) {
					deps.Gate = gateslot.Config{
						Tiers: map[string]gateslot.Tier{"tier0": {About: "unit"}},
						Gates: map[string]gateslot.GateKey{"card": {Tiers: []int{0}, Scope: "card"}},
					}
				},
				wantText: []string{`gates holds no key "webster-fix"`, `fix it with "lym config gate"`},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				fx, deps := newFixVerifyFixture(t, true)
				tt.arrange(&deps)
				st := &websterengine.State{}
				_, spawned, err := websterengine.FixVerifySpawnOrAttach(deps, st, &recoverFakeClock{now: time.Unix(0, 0)})
				if err == nil {
					t.Fatal("FixVerifySpawnOrAttach() error = nil; want the refusal")
				}
				for _, want := range tt.wantText {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("FixVerifySpawnOrAttach() error = %q; want it to contain %q", err, want)
					}
				}
				if spawned || len(fx.Reed.AddedSpecs) != 0 || len(st.VerifyFixers) != 0 {
					t.Errorf("spawned = %v, AddStrand calls = %d, records = %d; want no spawn and no record", spawned, len(fx.Reed.AddedSpecs), len(st.VerifyFixers))
				}
			})
		}
	})

	t.Run("a spawned strand whose run cannot be resolved is stopped and unrecorded", func(t *testing.T) {
		t.Parallel()
		fx, deps := newFixVerifyFixture(t, true)
		deps.ShuttleCfg.RunDir = t.TempDir()
		st := &websterengine.State{}
		_, spawned, err := websterengine.FixVerifySpawnOrAttach(deps, st, &recoverFakeClock{now: time.Unix(0, 0)})
		if err == nil || !strings.Contains(err.Error(), "way forward: transient, re-run `lym webster fix-verify`") {
			t.Fatalf("FixVerifySpawnOrAttach() error = %v; want the resolve refusal with its way forward", err)
		}
		if spawned || len(st.VerifyFixers) != 0 {
			t.Errorf("spawned = %v, records = %d; want no record", spawned, len(st.VerifyFixers))
		}
		if len(fx.Reed.AddedSpecs) != 1 || len(fx.Reed.RemovedGUIDs) != 1 {
			t.Errorf("AddStrand calls = %d, RemoveStrand calls = %v; want the one spawned strand removed", len(fx.Reed.AddedSpecs), fx.Reed.RemovedGUIDs)
		}
	})

	t.Run("a failed registration stops the strand and records nothing", func(t *testing.T) {
		t.Parallel()
		fx, deps := newFixVerifyFixture(t, true)
		deps.Register = func(string) error { return errors.New("no pane process") }
		st := &websterengine.State{}
		_, spawned, err := websterengine.FixVerifySpawnOrAttach(deps, st, &recoverFakeClock{now: time.Unix(0, 0)})
		if err == nil || !strings.Contains(err.Error(), "no pane process") || !strings.Contains(err.Error(), "way forward: transient, re-run `lym webster fix-verify`") {
			t.Fatalf("FixVerifySpawnOrAttach() error = %v; want the registration failure with its transient way forward", err)
		}
		if spawned || len(st.VerifyFixers) != 0 {
			t.Errorf("spawned = %v, records = %d; want no record", spawned, len(st.VerifyFixers))
		}
		if len(fx.Reed.AddedSpecs) != 1 || len(fx.Reed.RemovedGUIDs) != 1 {
			t.Errorf("AddStrand calls = %d, RemoveStrand calls = %v; want the one spawned strand removed", len(fx.Reed.AddedSpecs), fx.Reed.RemovedGUIDs)
		}
	})

	t.Run("spawns at the recovery role, records the strand and attaches on the next call", func(t *testing.T) {
		t.Parallel()
		fx, deps := newFixVerifyFixture(t, true)
		var registered []string
		deps.Register = func(guid string) error {
			registered = append(registered, guid)
			return nil
		}
		replyPath := websterengine.VerifyFixReplyPath(deps.Geom.ScratchDir)
		if err := os.WriteFile(replyPath, []byte("stale"), 0o644); err != nil {
			t.Fatalf("seed stale reply: %v", err)
		}
		st := &websterengine.State{}
		clk := &recoverFakeClock{now: time.Unix(0, 0)}

		rec, spawned, err := websterengine.FixVerifySpawnOrAttach(deps, st, clk)
		if err != nil || !spawned {
			t.Fatalf("FixVerifySpawnOrAttach() = _, %v, %v; want a spawn", spawned, err)
		}
		if _, err := os.Stat(replyPath); !os.IsNotExist(err) {
			t.Errorf("stat stale reply = %v; want it removed before the spawn", err)
		}
		spec := fx.Engine.LastSpec
		if !slices.Equal(registered, []string{rec.StrandGUID}) {
			t.Errorf("registered = %v; want the spawned strand %q", registered, rec.StrandGUID)
		}
		if spec.Role != gatefixer.RoleVerifyFixer || spec.ModelChoice.Model != "recovery-model" || !slices.Equal(spec.OutputFiles, []string{replyPath}) {
			t.Errorf("spec role %q, model %q, output files %v; want verify-fixer, recovery-model, [%s]", spec.Role, spec.ModelChoice.Model, spec.OutputFiles, replyPath)
		}
		if spec.PromptEngine != shuttlefake.EngineName {
			t.Errorf("spec PromptEngine = %q; want %q, the engine the recovery choice resolves to", spec.PromptEngine, shuttlefake.EngineName)
		}
		wantSkills, err := shuttlefake.Agents(t).Skills(agentconfig.RoleGateFixer, nil)
		if err != nil {
			t.Fatalf("Skills(gate-fixer) error = %v", err)
		}
		if spec.ConfigRole != agentconfig.RoleGateFixer || !slices.Equal(spec.Skills, wantSkills) {
			t.Errorf("spec config role %q, skills %v; want %q and its agents.yaml skills %v", spec.ConfigRole, spec.Skills, agentconfig.RoleGateFixer, wantSkills)
		}
		for _, want := range []string{websterengine.VerifyGateReportPath(fx.ReportsDir), replyPath, "lym gate test --gate webster-fix"} {
			if !strings.Contains(fx.Engine.LastPrompt, want) {
				t.Errorf("prompt lacks %q", want)
			}
		}
		if len(st.VerifyFixers) != 1 || st.VerifyFixers[0] != rec {
			t.Fatalf("records = %+v; want the one spawned record", st.VerifyFixers)
		}
		if rec.StrandGUID == "" || rec.ShuttleRunDir == "" || rec.EventsPath == "" || rec.SpawnedAt != "1970-01-01T00:00:00Z" || rec.Status != "" {
			t.Errorf("record = %+v; want the strand, run dir, events, the clock's spawn time and no status", rec)
		}

		again, spawned, err := websterengine.FixVerifySpawnOrAttach(deps, st, clk)
		if err != nil || spawned || again != rec || len(fx.Reed.AddedSpecs) != 1 {
			t.Errorf("second call = %p, %v, %v with %d AddStrand calls; want an attach to %p and no second spawn", again, spawned, err, len(fx.Reed.AddedSpecs), rec)
		}
	})

	t.Run("a terminal fixer is followed by a fresh spawn", func(t *testing.T) {
		t.Parallel()
		fx, deps := newFixVerifyFixture(t, true)
		st := &websterengine.State{VerifyFixers: []*websterengine.VerifyFixerState{{StrandGUID: "old", Status: websterengine.DigestStatusDead}}}
		rec, spawned, err := websterengine.FixVerifySpawnOrAttach(deps, st, &recoverFakeClock{now: time.Unix(0, 0)})
		if err != nil || !spawned || rec.StrandGUID == "old" || len(st.VerifyFixers) != 2 || len(fx.Reed.AddedSpecs) != 1 {
			t.Errorf("FixVerifySpawnOrAttach() = %+v, %v, %v with records %d; want a fresh second record", rec, spawned, err, len(st.VerifyFixers))
		}
	})
}

// failingStarter is a Starter whose every start fails with err.
type failingStarter struct{ err error }

func (s failingStarter) Start(shuttleengine.Spec) (*shuttleengine.Run, error) { return nil, s.err }

// TestFixerSpawnFailureIsAForkError pins that a cold fixer whose start fails reports a fork failure.
// The error keeps the start's own error and message, and classes as a fixer-fork transient.
func TestFixerSpawnFailureIsAForkError(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	startFailed := errors.New("no pane")
	tests := []struct {
		name       string
		spawn      func(t *testing.T) error
		wantPrefix string
	}{
		{
			name: "the cold verify-gate fixer",
			spawn: func(t *testing.T) error {
				_, deps := newFixVerifyFixture(t, true)
				deps.Starter = failingStarter{err: startFailed}
				_, _, err := websterengine.FixVerifySpawnOrAttach(deps, &websterengine.State{}, &recoverFakeClock{now: time.Unix(0, 0)})
				return err
			},
			wantPrefix: "webster: spawn the cold verify-gate fixer: ",
		},
		{
			name: "the plan fixer",
			spawn: func(t *testing.T) error {
				_, deps := newFixPlanFixture(t, testConflictFindings)
				deps.Starter = failingStarter{err: startFailed}
				_, _, err := websterengine.FixPlanSpawnOrAttach(deps, &websterengine.State{}, &recoverFakeClock{now: time.Unix(0, 0)})
				return err
			},
			wantPrefix: "webster: start the plan fixer: ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.spawn(t)

			if !errors.Is(err, websterengine.ErrFixerFork) || !errors.Is(err, startFailed) {
				t.Fatalf("spawn error = %v; want it to match ErrFixerFork and the start's error", err)
			}
			if !strings.HasPrefix(err.Error(), tt.wantPrefix) {
				t.Errorf("spawn error = %q; want it to start with %q", err, tt.wantPrefix)
			}
			if class := shedtransient.Class(err); class != shedengine.TransientFixerFork {
				t.Errorf("Class() = %q; want %q", class, shedengine.TransientFixerFork)
			}
		})
	}
}

// TestFixVerifyAwait pins the wait's classification and what each outcome stops, reads and removes.
func TestFixVerifyAwait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// arrange acts on the spawned fixer before the wait.
		arrange    func(t *testing.T, fx *recoverFixture, deps websterengine.FixVerifyDeps, rec *websterengine.VerifyFixerState)
		wait       func(cfg websterengine.Config) time.Duration
		wantStatus string
		wantReason string
		wantReply  string
		wantStop   bool
	}{
		{
			name: "a reply file is done",
			arrange: func(t *testing.T, fx *recoverFixture, deps websterengine.FixVerifyDeps, _ *websterengine.VerifyFixerState) {
				if err := os.WriteFile(websterengine.VerifyFixReplyPath(deps.Geom.ScratchDir), []byte("fixed a"), 0o644); err != nil {
					t.Fatalf("write reply: %v", err)
				}
			},
			wait:       websterengine.RecoveryWaitBudget,
			wantStatus: websterengine.DigestStatusDone,
			wantReply:  "fixed a",
			wantStop:   true,
		},
		{
			name: "a turn that ended without a reply is dead asking",
			arrange: func(t *testing.T, fx *recoverFixture, _ websterengine.FixVerifyDeps, rec *websterengine.VerifyFixerState) {
				fx.Engine.Events = []shuttleengine.Event{{Kind: shuttleengine.EventStop}}
				f, err := os.OpenFile(rec.EventsPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
				if err != nil {
					t.Fatalf("open events file: %v", err)
				}
				defer f.Close()
				if _, err := f.WriteString("{\"type\":\"stop\"}\n"); err != nil {
					t.Fatalf("append turn end: %v", err)
				}
			},
			wait:       websterengine.RecoveryWaitBudget,
			wantStatus: websterengine.DigestStatusDead,
			wantReason: websterengine.DeadReasonAsking,
			wantStop:   true,
		},
		{
			name:       "a live fixer without a reply is dead on the timeout",
			arrange:    func(*testing.T, *recoverFixture, websterengine.FixVerifyDeps, *websterengine.VerifyFixerState) {},
			wait:       websterengine.RecoveryWaitBudget,
			wantStatus: websterengine.DigestStatusDead,
			wantReason: websterengine.DeadReasonTimeout,
			wantStop:   true,
		},
		{
			name: "a gone strand is dead",
			arrange: func(_ *testing.T, fx *recoverFixture, _ websterengine.FixVerifyDeps, _ *websterengine.VerifyFixerState) {
				fx.Reed.Strands = nil
			},
			wait:       websterengine.RecoveryWaitBudget,
			wantStatus: websterengine.DigestStatusDead,
			wantReason: websterengine.DeadReasonDied,
		},
		{
			name: "a gone strand of an interrupted run is dead interrupted",
			arrange: func(t *testing.T, fx *recoverFixture, _ websterengine.FixVerifyDeps, rec *websterengine.VerifyFixerState) {
				path := filepath.Join(rec.ShuttleRunDir, "run.json")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("read run record: %v", err)
				}
				var run map[string]any
				if err := json.Unmarshal(data, &run); err != nil {
					t.Fatalf("decode run record: %v", err)
				}
				run["outcome"], run["interrupted"] = "stopped", true
				data, err = json.Marshal(run)
				if err != nil {
					t.Fatalf("encode run record: %v", err)
				}
				if err := os.WriteFile(path, data, 0o644); err != nil {
					t.Fatalf("write run record: %v", err)
				}
				fx.Reed.Strands = nil
			},
			wait:       websterengine.RecoveryWaitBudget,
			wantStatus: websterengine.DigestStatusDead,
			wantReason: gatefixer.DeadReasonInterrupted,
		},
		{
			name:       "a shorter wait returns running and stops nothing",
			arrange:    func(*testing.T, *recoverFixture, websterengine.FixVerifyDeps, *websterengine.VerifyFixerState) {},
			wait:       func(websterengine.Config) time.Duration { return 2 * time.Second },
			wantStatus: websterengine.DigestStatusRunning,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx, deps := newFixVerifyFixture(t, true)
			st := &websterengine.State{}
			clk := &recoverFakeClock{now: time.Unix(0, 0)}
			rec, _, err := websterengine.FixVerifySpawnOrAttach(deps, st, clk)
			if err != nil {
				t.Fatalf("FixVerifySpawnOrAttach() = %v", err)
			}
			tt.arrange(t, fx, deps, rec)

			result, err := websterengine.FixVerifyAwait(deps, rec, tt.wait(deps.Config), clk)
			if err != nil {
				t.Fatalf("FixVerifyAwait() = %v", err)
			}
			if result.Status != tt.wantStatus || result.DeadReason != tt.wantReason || result.Reply != tt.wantReply {
				t.Errorf("FixVerifyAwait() = %+v; want status %q, reason %q, reply %q", result, tt.wantStatus, tt.wantReason, tt.wantReply)
			}
			if stopped := slices.Contains(fx.Reed.RemovedGUIDs, rec.StrandGUID); stopped != tt.wantStop {
				t.Errorf("strand stopped = %v; want %v", stopped, tt.wantStop)
			}
			_, statErr := os.Stat(rec.ShuttleRunDir)
			if removed := os.IsNotExist(statErr); removed != (tt.wantStatus == websterengine.DigestStatusDone) {
				t.Errorf("run dir removed = %v; want removed only on done", removed)
			}
			if tt.wantStatus == websterengine.DigestStatusRunning {
				return
			}
			if !websterengine.RecordVerifyFixerTerminal(st, rec.StrandGUID, result) || rec.Status != tt.wantStatus || rec.DeadReason != tt.wantReason {
				t.Errorf("record after RecordVerifyFixerTerminal = %+v; want status %q, reason %q", rec, tt.wantStatus, tt.wantReason)
			}
		})
	}

	if websterengine.RecordVerifyFixerTerminal(&websterengine.State{}, "absent", &websterengine.FixVerifyResult{Status: websterengine.DigestStatusDone}) {
		t.Error("RecordVerifyFixerTerminal() over a state without the fixer = true; want false")
	}
}
