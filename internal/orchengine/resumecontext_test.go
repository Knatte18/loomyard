package orchengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// awayLine and presentLine end a pointer rendered under setOperatorAway's away file.
const (
	awayLine    = " The operator is away since 2026-01-02 03:04 +00:00: ask nothing you may settle yourself."
	presentLine = " The operator is present."
)

// setOperatorAway gives p an away file and returns the line a pointer rendered from p ends with.
// The file makes the operator away from another orch of the hub, and from p's own orch when away is true.
func setOperatorAway(t *testing.T, p *Paths, away bool) string {
	t.Helper()
	p.AwayPath, p.CreelName = filepath.Join(t.TempDir(), "away.json"), "ly:payments:orch"
	orchs, line := []string{"ly:orch"}, presentLine
	if away {
		orchs, line = append(orchs, p.CreelName), awayLine
	}
	for _, orch := range orchs {
		if _, _, err := slackengine.WriteAway(p.AwayPath, orch, true, time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
	}
	return line
}

func TestResumeContext_RendersPointerPerPhaseAndWritesMark(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	resumeText := func(t *testing.T, p Paths, stencils string) string {
		text, err := RenderResumePrompt(stencils, p.RolePath, "/handoffs/h.md")
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	tests := []struct {
		name         string
		state        State
		wantText     func(t *testing.T, p Paths, stencils string) string
		wantRoleFile bool
		// awayFile gives the paths an away file, which says the operator is away from this orch when away is true.
		awayFile bool
		away     bool
	}{
		{
			name:     "resuming returns the pending pointer verbatim and renders no role file",
			state:    State{Strand: "s1", Phase: PhaseResuming, PendingResume: "read the note at /n"},
			wantText: func(*testing.T, Paths, string) string { return "read the note at /n" },
		},
		{
			name:         "compacting renders the resume prompt naming the note",
			state:        State{Strand: "s1", Phase: PhaseCompacting, LastHandoff: "/handoffs/h.md"},
			wantText:     resumeText,
			wantRoleFile: true,
		},
		{name: "idle renders the reload prompt", state: State{Strand: "s1", Phase: PhaseIdle}, wantRoleFile: true},
		{name: "handoff-requested renders the reload prompt", state: State{Strand: "s1", Phase: PhaseHandoffRequested}, wantRoleFile: true},
		{name: "clearing renders the reload prompt", state: State{Strand: "s1", Phase: PhaseClearing}, wantRoleFile: true},
		{name: "resuming with no pending pointer renders the reload prompt", state: State{Strand: "s1", Phase: PhaseResuming}, wantRoleFile: true},
		{
			name:  "the reload pointer says the operator is away",
			state: State{Strand: "s1", Phase: PhaseIdle}, awayFile: true, away: true, wantRoleFile: true,
		},
		{
			name:  "the reload pointer says the operator is present",
			state: State{Strand: "s1", Phase: PhaseIdle}, awayFile: true, wantRoleFile: true,
		},
		{
			name:     "the resume pointer says the operator is away",
			state:    State{Strand: "s1", Phase: PhaseCompacting, LastHandoff: "/handoffs/h.md"},
			wantText: resumeText, awayFile: true, away: true, wantRoleFile: true,
		},
		{
			name:     "the resume pointer says the operator is present",
			state:    State{Strand: "s1", Phase: PhaseCompacting, LastHandoff: "/handoffs/h.md"},
			wantText: resumeText, awayFile: true, wantRoleFile: true,
		},
		{
			name:     "resuming with a pending pointer says the operator is away",
			state:    State{Strand: "s1", Phase: PhaseResuming, PendingResume: "read the note at /n"},
			wantText: func(*testing.T, Paths, string) string { return "read the note at /n" }, awayFile: true, away: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, stencils := testPaths(t), seedStencils(t)
			line := ""
			if tt.awayFile {
				line = setOperatorAway(t, &p, tt.away)
			}
			if err := SaveState(p, tt.state); err != nil {
				t.Fatal(err)
			}
			want := ""
			if tt.wantText != nil {
				want = tt.wantText(t, p, stencils)
			} else {
				var err error
				if want, err = RenderReloadPrompt(stencils, p.RolePath); err != nil {
					t.Fatal(err)
				}
			}

			got, err := ResumeContext(p, stencils, now)
			if err != nil {
				t.Fatal(err)
			}
			if got != want+line {
				t.Errorf("ResumeContext = %q, want %q", got, want+line)
			}
			mark, found, err := ReadResumeMark(p)
			if err != nil || !found || mark.Text != want || !mark.At.Equal(now) {
				t.Errorf("mark = %+v, %v, %v; want the text %q at %v", mark, found, err, want, now)
			}
			if _, err := os.Stat(p.RolePath); (err == nil) != tt.wantRoleFile {
				t.Errorf("role file rendered = %v, want %v", err == nil, tt.wantRoleFile)
			}
			if tt.wantRoleFile {
				if role, err := os.ReadFile(p.RolePath); err != nil || !strings.Contains(string(role), "Decision for <slug>:") {
					t.Errorf("role file = %q, %v; want it rendered", role, err)
				}
			}
		})
	}
}

func TestResumeContext_FailureReturnsErrorAndWritesNoMark(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		setup func(t *testing.T, p Paths, stencils string)
	}{
		{"missing stencil", func(t *testing.T, p Paths, stencils string) {
			if err := SaveState(p, State{Strand: "s1", Phase: PhaseIdle}); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(stencilstore.Path(stencils, reloadStencilName)); err != nil {
				t.Fatal(err)
			}
		}},
		{"no state file", func(*testing.T, Paths, string) {}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, stencils := testPaths(t), seedStencils(t)
			tt.setup(t, p, stencils)
			text, err := ResumeContext(p, stencils, time.Now())
			if err == nil {
				t.Fatalf("ResumeContext = %q, nil; want an error", text)
			}
			if _, found, err := ReadResumeMark(p); err != nil || found {
				t.Errorf("mark found = %v, %v; want none", found, err)
			}
		})
	}
}
