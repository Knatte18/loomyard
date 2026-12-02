// shuttleengines_test.go verifies the engine registry.
// It builds the set from a shuttle config and refuses an unregistered engine from any layer.
// It also keeps the set equal to modelspec's closed engine names.

package shuttleengines

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// forksWithoutAuditEngine declares RequirementForks through Supports but has no ForkAuditor.
type forksWithoutAuditEngine struct{ shuttleengine.Engine }

func (forksWithoutAuditEngine) Supports(req shuttleengine.Requirement) bool {
	return req == shuttleengine.RequirementForks
}

// writeLocalLayer writes content as module's local layer file under anchor.
func writeLocalLayer(t *testing.T, anchor, module, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(anchor, lymdirs.LymDirName), 0o755); err != nil {
		t.Fatalf("mkdir _lym: %v", err)
	}
	localFile := configengine.LocalFile(anchor, module)
	if err := os.MkdirAll(filepath.Dir(localFile), 0o755); err != nil {
		t.Fatalf("mkdir local dir: %v", err)
	}
	if err := os.WriteFile(localFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write local file: %v", err)
	}
}

// loadWithLocalEngine loads a shuttle config over a temp anchor whose local layer file sets engine: bogus.
func loadWithLocalEngine(t *testing.T) shuttleengine.Config {
	t.Helper()
	anchor := t.TempDir()
	writeLocalLayer(t, anchor, "shuttle", "engine: bogus\n")
	cfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: anchor}, "shuttle")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	return cfg
}

// invalidClaudeConfigFixture builds a temp anchor whose claude.local.yaml holds a key the local layer refuses.
// The anchor's shuttle.local.yaml holds two prompt-cache roles,
// and the fixture returns the shuttle config loaded over it.
func invalidClaudeConfigFixture(t *testing.T) (shuttleengine.Config, configengine.Dirs) {
	t.Helper()
	anchor := t.TempDir()
	writeLocalLayer(t, anchor, "claude", "binary: /x\n")
	writeLocalLayer(t, anchor, "shuttle", "claude_prompt_cache_ttl_roles:\n  alpha: 5m\n  beta: 1h\n")
	dirs := configengine.Dirs{Anchor: anchor}
	cfg, err := shuttleengine.LoadConfig(dirs, "shuttle")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	return cfg, dirs
}

// assertBadClaudeConfigRefusesOnlyARunStart pins that a claude.yaml the local layer refuses stops a run start.
// Stopping a strand and reading activity, waits and session states still work.
func assertBadClaudeConfigRefusesOnlyARunStart(t *testing.T, set shuttleengine.EngineSet, cfg shuttleengine.Config, dirs configengine.Dirs) {
	t.Helper()
	reed := &shuttlefake.Reed{Strands: []reedengine.StrandStatus{{GUID: "live-guid", Name: "alpha", Live: true}}}
	runner := shuttleengine.NewRunner(reed, set, dirs.Anchor, dirs.Anchor, cfg)

	if err := runner.StopStrand("live-guid"); err != nil {
		t.Fatalf("StopStrand: %v", err)
	}
	if got, want := reed.RemovedGUIDs, []string{"live-guid"}; !reflect.DeepEqual(got, want) {
		t.Errorf("RemovedGUIDs = %v; want %v", got, want)
	}
	if _, err := shuttleengine.ReadAgentActivity(cfg, dirs.Anchor, set); err != nil {
		t.Errorf("ReadAgentActivity: %v", err)
	}
	if _, err := shuttleengine.ReadAgentWaits(cfg, dirs.Anchor, set, time.Now()); err != nil {
		t.Errorf("ReadAgentWaits: %v", err)
	}
	if _, err := shuttleengine.ReadSessionStates(cfg, dirs.Anchor, set, time.Now()); err != nil {
		t.Errorf("ReadSessionStates: %v", err)
	}

	// A strand no run record names is driven without loading engine config, so the refusal is never a config error.
	shortCfg := cfg
	shortCfg.SendReadyTimeoutS = 1
	recordless := shuttleengine.NewRunner(reed, set, dirs.Anchor, dirs.Anchor, shortCfg)
	for name, call := range map[string]func() error{
		"Send":      func() error { return recordless.Send("live-guid", "hello") },
		"Interrupt": func() error { return recordless.Interrupt("live-guid") },
	} {
		if err := call(); err != nil && strings.Contains(err.Error(), "claude.local.yaml") {
			t.Errorf("recordless %s error = %v; want no engine config error", name, err)
		}
	}

	spec := shuttleengine.Spec{Prompt: "p", PromptEngine: runner.EngineName(shuttleengine.ModelChoice{}), OutputFiles: []string{filepath.Join(dirs.Anchor, "out.md")}}
	_, err := runner.Start(spec)
	if err == nil {
		t.Fatal("Start accepted a run over an invalid claude.yaml")
	}
	for _, want := range []string{"claude.local.yaml", "binary"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Start error %q does not contain %q", err, want)
		}
	}
}

// TestNew pins the set the template config builds and the refusal of an engine name no layer may smuggle in.
func TestNew(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	templateCfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: t.TempDir()}, "shuttle")
	if err != nil {
		t.Fatalf("LoadConfig over the template: %v", err)
	}

	forksWithoutAudit := map[string]constructor{
		"nofork": func(shuttleengine.Config, configengine.Dirs, LaunchSeams, shuttleengine.Worktree) shuttleengine.Engine {
			return forksWithoutAuditEngine{}
		},
	}
	unregistered := []string{"bogus", "registered engines: claude", "shuttle.engine in shuttle.yaml"}
	invalidClaudeCfg, invalidClaudeDirs := invalidClaudeConfigFixture(t)
	tests := []struct {
		name         string
		cfg          shuttleengine.Config
		dirs         configengine.Dirs
		constructors map[string]constructor
		// worktree, when set, builds the set through NewForWorktree with it.
		worktree *shuttleengine.Worktree
		wantErr  []string
		// after, when set, runs against the built set.
		after func(t *testing.T, set shuttleengine.EngineSet)
	}{
		{name: "TemplateConfig", cfg: templateCfg},
		{name: "ToldWorktree", cfg: templateCfg, worktree: &shuttleengine.Worktree{Name: "beam-a", Kind: shuttleengine.WorktreeBeam}},
		{name: "InvalidEngineConfig", cfg: invalidClaudeCfg, dirs: invalidClaudeDirs, after: func(t *testing.T, set shuttleengine.EngineSet) {
			assertBadClaudeConfigRefusesOnlyARunStart(t, set, invalidClaudeCfg, invalidClaudeDirs)
		}},
		{name: "UnregisteredEngine", cfg: shuttleengine.Config{Engine: "bogus"}, wantErr: unregistered},
		{name: "UnregisteredEngineFromLocalLayer", cfg: loadWithLocalEngine(t), wantErr: unregistered},
		{name: "EngineDeclaringForksWithoutAudit", cfg: shuttleengine.Config{Engine: "nofork"}, constructors: forksWithoutAudit, wantErr: []string{`engine "nofork" declares forks but cannot audit them`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var set shuttleengine.EngineSet
			var err error
			if tt.constructors != nil {
				set, err = build(tt.cfg, tt.dirs, tt.constructors, LaunchSeams{}, shuttleengine.Worktree{})
			} else if tt.worktree != nil {
				set, err = NewForWorktree(tt.cfg, tt.dirs, *tt.worktree)
			} else {
				set, err = New(tt.cfg, tt.dirs)
			}
			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("New(%q) accepted a set it must refuse", tt.cfg.Engine)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("New error %q does not contain %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			engine, err := set.Lookup("")
			if err != nil {
				t.Fatalf("Lookup of the default: %v", err)
			}
			if _, ok := engine.(*claudeengine.Claude); !ok {
				t.Errorf("default engine = %T; want *claudeengine.Claude", engine)
			}
			if got, want := set.Names(), []string{"claude", "codex"}; !reflect.DeepEqual(got, want) {
				t.Errorf("Names() = %v; want %v", got, want)
			}
			if tt.after != nil {
				tt.after(t, set)
			}
		})
	}
}

// TestNames_EqualModelspecEngineNames pins that the registry and modelspec's closed set name the same engines,
// and that modelspec hands out a copy.
func TestNames_EqualModelspecEngineNames(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	if got, want := Names(), modelspec.EngineNames(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Names() = %v; want modelspec.EngineNames() = %v", got, want)
	}

	// A caller overwriting the slice it was handed must not change the closed set.
	modelspec.EngineNames()[0] = "overwritten"
	if got, want := Names(), modelspec.EngineNames(); !reflect.DeepEqual(got, want) {
		t.Errorf("after overwriting a returned slice, Names() = %v; want modelspec.EngineNames() = %v", got, want)
	}
}

// TestEnvScrub_MatchesTmuxkitServerEnviron pins every engine's scrub against the kit's server-environment filter.
// It also pins the union over several entries as sorted and deduplicated.
func TestEnvScrub_MatchesTmuxkitServerEnviron(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	environ := []string{
		"HOME=/home/x", "CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=cli", "CLAUDE_CONFIG_DIR=/x", "CLAUDE_CODEX=keep", "CODEX_HOME=/home/x/.lym/codex",
		logger.TraceIDEnv + "=abc", "LYM_STRAND_NAME=ab:orch", "LYM_PARENT=ab:driver", pauserecord.RunProcessEnv + "=1", "LYM_OTHER=keep", "PATH=/bin",
	}

	clean, _ := EnvScrub().Apply(environ)
	for _, entry := range clean {
		if strings.HasPrefix(entry, "CLAUDE_CONFIG_DIR=") {
			t.Errorf("EnvScrub().Apply left %q; want the account's config directory scrubbed", entry)
		}
	}
	var want []string
	for _, entry := range clean {
		switch strings.SplitN(entry, "=", 2)[0] {
		case logger.TraceIDEnv, "LYM_STRAND_NAME", "LYM_PARENT", pauserecord.RunProcessEnv:
		default:
			want = append(want, entry)
		}
	}
	if got := tmuxkit.ServerEnviron(environ); !reflect.DeepEqual(got, want) {
		t.Errorf("tmuxkit.ServerEnviron = %q; want %q", got, want)
	}

	union := scrubOf(map[string]entry{
		"one": {scrub: reedengine.EnvScrub{Names: []string{"B", "A"}, Prefixes: []string{"Y_", "X_"}}},
		"two": {scrub: reedengine.EnvScrub{Names: []string{"B", "C"}, Prefixes: []string{"X_"}}},
	})
	wantUnion := reedengine.EnvScrub{Names: []string{"A", "B", "C"}, Prefixes: []string{"X_", "Y_"}}
	if !reflect.DeepEqual(union, wantUnion) {
		t.Errorf("scrubOf = %+v; want %+v", union, wantUnion)
	}
}

// TestAccountKeeper pins that the registry's account keeper is the claude engine, built over the told worktree.
func TestAccountKeeper(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	keeper, ok := AccountKeeper(configengine.Dirs{}, shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask})
	if _, isClaude := keeper.(*claudeengine.Claude); !ok || !isClaude {
		t.Errorf("AccountKeeper() = %T, %v; want the claude engine and true", keeper, ok)
	}
}

// namingEngine is an engine that also implements reedengine.SessionNamer.
type namingEngine struct{ shuttleengine.Engine }

func (namingEngine) SessionNameDrift(string, string, string) bool { return false }

func (namingEngine) SessionIdle(string) bool { return false }

func (namingEngine) RenameText(want string) string { return want }

// TestSessionNamers pins that the claude and empty tags both map to the claude engine and no other tag is present,
// and that namersOf maps only the engines that implement a session namer.
func TestSessionNamers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	namers := SessionNamers(configengine.Dirs{})
	if len(namers) != 2 {
		t.Errorf("SessionNamers tags = %v; want exactly claude and the empty tag", namers)
	}
	for _, tag := range []string{"claude", ""} {
		if _, ok := namers[tag].(*claudeengine.Claude); !ok {
			t.Errorf("SessionNamers[%q] = %T; want *claudeengine.Claude", tag, namers[tag])
		}
	}

	got := namersOf(map[string]shuttleengine.Engine{
		"naming":   namingEngine{},
		"unnaming": forksWithoutAuditEngine{},
	})
	if len(got) != 1 {
		t.Errorf("namersOf tags = %v; want only naming", got)
	}
	if _, ok := got["naming"]; !ok {
		t.Errorf("namersOf = %v; want the engine implementing SessionNamer under its name", got)
	}
}

// readingEngine answers transcript location, transcript reading and pricing with fixed values.
type readingEngine struct{ shuttleengine.Engine }

func (readingEngine) LocateSessions(worktree string) ([]shuttleengine.LocatedSession, error) {
	return []shuttleengine.LocatedSession{{TranscriptRef: shuttleengine.TranscriptRef{ID: worktree}}}, nil
}

func (readingEngine) ReadSession(s shuttleengine.LocatedSession) (shuttleengine.SessionRead, error) {
	return shuttleengine.SessionRead{Main: shuttleengine.TranscriptRead{ID: s.ID}}, nil
}

func (readingEngine) PriceMessage(model string, u shuttleengine.MessageUsage) (float64, bool) {
	return float64(u.Output), model == "known"
}

// TestRecordReaders pins that the claude entry carries all three capabilities as adapters that hide the engine,
// and that readsOf sets exactly the capabilities an engine implements and forwards each to it.
// It also pins that readers built over a hub's dirs find the sessions of a registered numbered account.
// It sets HOME, XDG_STATE_HOME and CLAUDE_CONFIG_DIR, so it does not run in parallel.
func TestRecordReaders(t *testing.T) {
	tiergate.Require(t, 0)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	claude, ok := RecordReaders(configengine.Dirs{})["claude"]
	if !ok {
		t.Fatalf("RecordReaders has no claude entry")
	}
	if claude.Transcripts == nil || claude.Pricer == nil || claude.Instructions == nil {
		t.Fatalf("RecordReaders[claude] = %+v; want all three capabilities set", claude)
	}
	for name, capability := range map[string]any{"Transcripts": claude.Transcripts, "Pricer": claude.Pricer, "Instructions": claude.Instructions} {
		if _, isEngine := capability.(shuttleengine.Engine); isEngine {
			t.Errorf("RecordReaders[claude].%s = %T; want an adapter that is not an Engine", name, capability)
		}
	}
	if got, want := claude.Instructions.InstructionFiles(), (&claudeengine.Claude{}).InstructionFiles(); !reflect.DeepEqual(got, want) {
		t.Errorf("Instructions.InstructionFiles() = %v; want the engine's own %v", got, want)
	}

	bare := readsOf(map[string]shuttleengine.Engine{"bare": forksWithoutAuditEngine{}})["bare"]
	if bare.Transcripts != nil || bare.Pricer != nil || bare.Instructions != nil {
		t.Errorf("readsOf(non-reading engine) = %+v; want all three nil", bare)
	}

	reading := readsOf(map[string]shuttleengine.Engine{"reading": readingEngine{}})["reading"]
	sessions, err := reading.Transcripts.LocateSessions("/wt")
	if err != nil || len(sessions) != 1 || sessions[0].ID != "/wt" {
		t.Errorf("LocateSessions = %v, %v; want the engine's fixed session", sessions, err)
	}
	read, err := reading.Transcripts.ReadSession(shuttleengine.LocatedSession{TranscriptRef: shuttleengine.TranscriptRef{ID: "s.jsonl"}})
	if err != nil || read.Main.ID != "s.jsonl" {
		t.Errorf("ReadSession = %v, %v; want the engine's fixed read", read, err)
	}
	if usd, priced := reading.Pricer.PriceMessage("known", shuttleengine.MessageUsage{Output: 7}); usd != 7 || !priced {
		t.Errorf("PriceMessage(known) = %v, %v; want 7, true", usd, priced)
	}
	if reading.Instructions != nil {
		t.Errorf("readsOf(reading engine).Instructions = %v; want nil", reading.Instructions)
	}

	board, anchor, accountDir := t.TempDir(), t.TempDir(), filepath.Join(home, ".claude-account2")
	keeper, ok := AccountKeeper(configengine.Dirs{}, shuttleengine.Worktree{})
	if !ok {
		t.Fatal("AccountKeeper() found none")
	}
	if err := keeper.RegisterAccount(2); err != nil {
		t.Fatalf("RegisterAccount(2) = %v; want nil", err)
	}
	projectDir := filepath.Join(accountDir, "projects", "-hub-task")
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "main.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	listed, ok := RecordReaders(configengine.Dirs{Board: board, Anchor: anchor})["claude"]
	if !ok {
		t.Fatal("RecordReaders(hub dirs) has no claude entry")
	}
	located, err := listed.Transcripts.LocateSessions("/hub/task")
	if err != nil || len(located) != 1 || located[0].ID != "main.jsonl" {
		t.Fatalf("LocateSessions under a registered numbered account = %+v, %v; want the one session main.jsonl", located, err)
	}
	if read, err := listed.Transcripts.ReadSession(located[0]); err != nil || read.Main.ID != "main.jsonl" {
		t.Errorf("ReadSession under a registered numbered account = %+v, %v; want the session main.jsonl", read, err)
	}
}

// TestToolBoundaryRenderer pins that the claude entry renders the hook output as the engine does.
// The codex entry renders one and wakes an idle session itself; an unknown name renders none.
func TestToolBoundaryRenderer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	renderer, ok := ToolBoundaryRenderer("claude")
	if !ok {
		t.Fatal("ToolBoundaryRenderer(claude) found none")
	}
	got, err := renderer.HookOutput(shuttleengine.HookEventStop, "mail", "")
	want, wantErr := claudeengine.New().HookOutput(shuttleengine.HookEventStop, "mail", "")
	if err != nil || wantErr != nil || string(got) != string(want) {
		t.Errorf("HookOutput = %s, %v; want the engine's %s", got, err, want)
	}
	codex, ok := ToolBoundaryRenderer("codex")
	if _, wakes := codex.(shuttleengine.IdleWaker); !ok || !wakes {
		t.Errorf("ToolBoundaryRenderer(codex) = %T, %v; want a renderer that is an IdleWaker", codex, ok)
	}
	if _, ok := ToolBoundaryRenderer("nope"); ok {
		t.Error("ToolBoundaryRenderer(nope) found one; want none")
	}
}

// TestBatchingNudger pins that the claude and codex entries have the batching nudge, silent for a run with no state file,
// and that an unknown name has none.
func TestBatchingNudger(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, name := range []string{"claude", "codex"} {
		nudger, ok := BatchingNudger(name)
		if !ok {
			t.Fatalf("BatchingNudger(%s) found none", name)
		}
		statePath := t.TempDir() + "/absent.json"
		got, err := nudger.BatchingNudge(statePath, []byte(`{"transcript_path":"/absent.jsonl","tool_use_id":"call-1","tool_name":"Bash","tool_input":{"command":"ls"}}`))
		if err != nil || got != nil {
			t.Errorf("BatchingNudger(%s).BatchingNudge(no state file) = %s, %v; want no output and no error", name, got, err)
		}
	}
	if _, ok := BatchingNudger("nope"); ok {
		t.Error("BatchingNudger(nope) found one; want none")
	}
}

// TestConfigModules_ClaudeCheckLoad pins that the claude module's load check passes the template.
// It also pins that the check refuses a keep-warm cap or a batching threshold a run start would refuse.
func TestConfigModules_ClaudeCheckLoad(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	var checkLoad func(configengine.Dirs) error
	for _, module := range ConfigModules() {
		if module.Name == "claude" {
			checkLoad = module.CheckLoad
		}
	}
	if checkLoad == nil {
		t.Fatal("ConfigModules() holds no claude module")
	}

	if err := checkLoad(configengine.Dirs{Anchor: t.TempDir()}); err != nil {
		t.Errorf("CheckLoad over the template = %v; want nil", err)
	}

	refusals := []struct {
		name  string
		local string
		key   string
	}{
		{"KeepWarmCapTooShort", "keep_warm_cap: 10s\n", "keep_warm_cap"},
		{"BatchingRunBelowOne", "batching_nudge: {enabled: true, lookup_chain: true, read_slice: true, edit_chain: true, context_tokens: 150000, lookup_run: 0, edit_run: 2, slice_lines: 2000, max_nudges: 5}\n", "batching_nudge.lookup_run"},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchor := t.TempDir()
			writeLocalLayer(t, anchor, "claude", tt.local)
			err := checkLoad(configengine.Dirs{Anchor: anchor})
			if err == nil || !strings.Contains(err.Error(), tt.key) || !strings.Contains(err.Error(), "lym config claude") {
				t.Errorf("CheckLoad over %q = %v; want a refusal naming %s and lym config claude", tt.local, err, tt.key)
			}
		})
	}
}
