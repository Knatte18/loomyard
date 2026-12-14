// preset_test.go covers lym config preset: each shipped preset written into a hub's config, and the verb's refusals.

package configcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestApplyPreset pins the preset verb.
// A shipped preset writes each of its modules into the hub file and commits each,
// so the gate runs under the preset's row with its build and tier, the lenses take the language's set,
// and the code roles load the language's skills.
// A language with no preset, a worktree of no hub and a guard refusal write nothing.
// A write left uncommitted stops the preset at that module.
// A failed push after a commit does not, and the notice reports it.
func TestApplyPreset(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		language string
		// noHub runs the verb in a worktree that belongs to no hub.
		noHub       bool
		guard       func(module string) (string, error)
		commitErr   error
		wantCode    int
		wantCommits int
		// wantWritten is the envelope's written list; nil skips the check.
		wantWritten []string
		// wantErr is a substring of the error envelope's error field; empty for a success.
		wantErr string
		// wantNotice is a substring of the envelope's notice field; empty for an envelope with none.
		wantNotice string
		// wantBuild and wantTier0 are the hub's build and tier0 commands after a success; empty skips the config check.
		wantBuild, wantTier0 string
		// wantSkills is the hub's language.skills after a success.
		wantSkills []string
	}{
		{
			name:        "the typescript preset sets the vitest gate, the typescript lenses and the typescript skills",
			language:    "typescript",
			wantCommits: 3,
			wantWritten: []string{"gate", "lenses", "language"},
			wantBuild:   "{ [ -f node_modules/.package-lock.json ] && [ ! package-lock.json -nt node_modules/.package-lock.json ] && [ ! package.json -nt node_modules/.package-lock.json ]; } || npm ci --ignore-scripts && npx tsc --noEmit",
			wantTier0:   "npx vitest run {targets} {args}",
			wantSkills:  []string{"scribe:typescript-comments", "scribe:typescript-testing", "scribe:typescript-build"},
		},
		{
			name:        "the python preset sets the pytest gate, the python lenses, the python skills, rope and the python guard",
			language:    "python",
			wantCommits: 4,
			wantWritten: []string{"gate", "lenses", "language", "shuttle"},
			wantBuild:   "uv venv --relocatable --allow-existing .venv && uv export --frozen --no-emit-project --format requirements-txt --output-file .venv/requirements.txt && uv pip install --python .venv/bin/python -r .venv/requirements.txt",
			wantTier0:   `.venv/bin/python -m pytest {targets} -m "not slow" {args}`,
			wantSkills:  []string{"scribe:python-comments", "scribe:python-testing", "scribe:python-build"},
		},
		{
			name:        "the rust preset sets the nextest gate and the rust lenses",
			language:    "rust",
			wantCommits: 2,
			wantWritten: []string{"gate", "lenses"},
			wantBuild:   "cargo test --workspace --locked --no-run",
			wantTier0:   "cargo nextest run --workspace --locked {args}",
		},
		{name: "a row with no preset is refused naming the languages that have one", language: "go", wantCode: 1, wantErr: "one of python, typescript, rust"},
		{name: "a language the table lacks is refused", language: "zig", wantCode: 1, wantErr: `the language "zig" has no preset`},
		{name: "a worktree of no hub is refused", language: "typescript", noHub: true, wantCode: 1, wantErr: "belongs to no hub"},
		{
			name:     "a write the guard refuses writes nothing",
			language: "typescript",
			guard:    func(string) (string, error) { return "refused: write from the prime", nil },
			wantCode: 1,
			wantErr:  "refused: write from the prime",
		},
		{
			name:     "a guard that refuses a later module writes no earlier one",
			language: "typescript",
			guard: func(module string) (string, error) {
				if module == "language" {
					return "refused: the language config", nil
				}
				return "", nil
			},
			wantCode: 1,
			wantErr:  "refused: the language config",
		},
		{
			name:        "a write left uncommitted stops the preset at its module",
			language:    "typescript",
			commitErr:   errors.New("commit failed"),
			wantCode:    1,
			wantCommits: 1,
			wantWritten: []string{},
			wantErr:     "the typescript preset stopped at the gate config",
		},
		{
			name:        "a failed push after a commit does not stop the preset",
			language:    "typescript",
			commitErr:   &fabricengine.PushFailedError{Err: errors.New("push rejected")},
			wantCommits: 3,
			wantWritten: []string{"gate", "lenses", "language"},
			wantNotice:  "the lenses config is committed in " + fabriclayout.BoltDirName + " but not pushed: push rejected",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newHubFixture(t)
			dirs := dirsOf(fx.layout)
			if tt.noHub {
				dirs = worktreeDirs(fx.worktree)
			}
			dirs.hubWriteGuard = tt.guard
			commit := &fakeHubCommit{err: tt.commitErr}
			var out bytes.Buffer

			code, _ := applyPreset(dirs, &out, langtable.Shipped(), tt.language, commit.commitFunc())

			if code != tt.wantCode {
				t.Errorf("applyPreset(%q) = %d; want %d; output: %q", tt.language, code, tt.wantCode, out.String())
			}
			if commit.calls != tt.wantCommits {
				t.Errorf("hub commit ran %d times; want %d", commit.calls, tt.wantCommits)
			}
			var envelope struct {
				OK      bool     `json:"ok"`
				Error   string   `json:"error"`
				Written []string `json:"written"`
				Notice  string   `json:"notice"`
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("output is no JSON envelope: %v; got %q", err, out.String())
			}
			if envelope.OK != (tt.wantErr == "") || !strings.Contains(envelope.Error, tt.wantErr) {
				t.Errorf("envelope ok = %v, error = %q; want ok %v and an error holding %q", envelope.OK, envelope.Error, tt.wantErr == "", tt.wantErr)
			}
			if tt.wantWritten != nil && !slices.Equal(envelope.Written, tt.wantWritten) {
				t.Errorf("envelope written = %v; want %v", envelope.Written, tt.wantWritten)
			}
			if (envelope.Notice == "") != (tt.wantNotice == "") || !strings.Contains(envelope.Notice, tt.wantNotice) {
				t.Errorf("envelope notice = %q; want one holding %q", envelope.Notice, tt.wantNotice)
			}
			if tt.wantTier0 == "" {
				return
			}
			board := configengine.Dirs{Board: fx.board}
			gate, err := gateslot.LoadConfig(board)
			if err != nil {
				t.Fatalf("gateslot.LoadConfig() error = %v; want nil", err)
			}
			if got := gate.Language().Name; got != tt.language {
				t.Errorf("gate row = %q; want %q", got, tt.language)
			}
			if got := gate.Build.Command; got != tt.wantBuild {
				t.Errorf("gate build command = %q; want %q", got, tt.wantBuild)
			}
			if got := gate.Tiers["tier0"].Command; got != tt.wantTier0 {
				t.Errorf("gate tier0 command = %q; want %q", got, tt.wantTier0)
			}
			if got := gate.Gates["webster"].Scope; got != "diff" {
				t.Errorf("gate webster scope = %q; want diff", got)
			}
			lensConfig, err := lenses.Load(board)
			if err != nil {
				t.Fatalf("lenses.Load() error = %v; want nil", err)
			}
			if lensConfig.LensSet != tt.language {
				t.Errorf("lens set = %q; want %q", lensConfig.LensSet, tt.language)
			}
			languageConfig, err := languageconfig.Load(board)
			if err != nil {
				t.Fatalf("languageconfig.Load() error = %v; want nil", err)
			}
			if !slices.Equal(languageConfig.Skills, tt.wantSkills) {
				t.Errorf("language skills = %v; want %v", languageConfig.Skills, tt.wantSkills)
			}
		})
	}
}
