package orchengine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/contracts/orchrole"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	testRolePath         = "/orch/role.md"
	testNoteTemplatePath = "/orch/note-template.md"
)

func seedStencils(t *testing.T) string {
	t.Helper()
	return stencilkit.Seed(t)
}

//testtiming:keep pins the pointer's one-line shape and the autonomy line with no presence path
func TestWithLaunchFacts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const pointer = "Read the role at /orch/role.md."
	offLine, haltsLine, fullLine := autonomyLines[stopclass.LevelOff], autonomyLines[stopclass.LevelHalts], autonomyLines[stopclass.LevelFull]
	tests := []struct {
		name string
		// presence is the presence the file holds; noPath leaves the presence path empty instead.
		presence slackengine.Presence
		noPath   bool
		// autonomy is the seam's answer; nilSeam leaves the seam nil instead.
		autonomy stopclass.Level
		nilSeam  bool
		want     string
	}{
		{name: "HaltsUnderSlack", presence: slackengine.PresenceSlack, autonomy: stopclass.LevelHalts, want: pointer + presenceLine + haltsLine},
		{name: "OffUnderSlack", presence: slackengine.PresenceSlack, autonomy: stopclass.LevelOff, want: pointer + presenceLine + offLine},
		{name: "FullUnderSlack", presence: slackengine.PresenceSlack, autonomy: stopclass.LevelFull, want: pointer + presenceLine + fullLine},
		{name: "HaltsUnderTerminal", presence: slackengine.PresenceTerminal, autonomy: stopclass.LevelHalts, want: pointer + haltsLine},
		{name: "OffUnderTerminal", presence: slackengine.PresenceTerminal, autonomy: stopclass.LevelOff, want: pointer + offLine},
		{name: "FullUnderTerminal", presence: slackengine.PresenceTerminal, autonomy: stopclass.LevelFull, want: pointer + fullLine},
		{name: "HaltsWithNoPresencePath", noPath: true, autonomy: stopclass.LevelHalts, want: pointer + haltsLine},
		{name: "OffWithNoPresencePath", noPath: true, autonomy: stopclass.LevelOff, want: pointer + offLine},
		{name: "NilSeamReadsOff", presence: slackengine.PresenceSlack, nilSeam: true, want: pointer + presenceLine + offLine},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var p Paths
			if !tt.noPath {
				p.SlackPresencePath = presenceFileIn(t, tt.presence)
			}
			if !tt.nilSeam {
				p.Autonomy = func() stopclass.Level { return tt.autonomy }
			}
			got := WithLaunchFacts(p, pointer)
			if got != tt.want {
				t.Errorf("WithLaunchFacts = %q, want %q", got, tt.want)
			}
			if strings.Contains(got, "\n") {
				t.Errorf("WithLaunchFacts = %q, want one line", got)
			}
		})
	}
}

func TestRenderFiles_WriteWithoutLeadingComment(t *testing.T) {
	tiergate.Require(t, 0)
	cases := []struct {
		name   string
		file   string
		render func(dir, path string) error
		want   []string
		// gone lists text the render must not carry.
		gone []string
	}{
		{name: "role", file: "role.md", render: func(_, path string) error { return RenderRoleFile(Paths{RolePath: path}) },
			want: []string{"Decision for <slug>:"},
			gone: []string{"## Hub-wide rules", "## This orch's rules"}},
		{name: "note template", file: "note-template.md", render: RenderNoteTemplateFile},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "orch", c.file)
			if err := c.render(seedStencils(t), path); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(data) == 0 {
				t.Errorf("%s file is empty", c.name)
			}
			if strings.Contains(string(data), "<!--") {
				t.Errorf("%s file keeps the stencil's leading comment", c.name)
			}
			for _, want := range c.want {
				if !strings.Contains(string(data), want) {
					t.Errorf("%s file lacks %q", c.name, want)
				}
			}
			for _, gone := range c.gone {
				if strings.Contains(string(data), gone) {
					t.Errorf("%s file carries %q", c.name, gone)
				}
			}
		})
	}
}

// TestRenderRoleFile_RendersWhatTheWorktreeHasActive pins the view a render reads.
// The role points to a request mail's file only for a request that can reach the orch.
// The autonomy file holds the settlement table's column of the orch's own level, and the levels file the whole table.
// Every on-demand file is written beside the role, free of its comment and of unfilled markers.
// The role names each on-demand file that no request owns.
func TestRenderRoleFile_RendersWhatTheWorktreeHasActive(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	requestFiles := map[RoleRequest]string{
		RequestDiscussionReview: "role-record-review.md",
		RequestCodeReview:       "role-code-review.md",
		RequestDriftJudge:       "role-drift-judge.md",
		RequestRowReached:       "role-row-reached.md",
	}
	requestOfFile := make(map[string]RoleRequest, len(requestFiles))
	for request, file := range requestFiles {
		requestOfFile[file] = request
	}
	everyRequest := map[RoleRequest]bool{}
	for request := range requestFiles {
		everyRequest[request] = true
	}
	tests := []struct {
		name     string
		level    stopclass.Level
		requests map[RoleRequest]bool
		// nilSeams leaves the autonomy and request seams nil, which read the off level with every request on.
		nilSeams bool
		// header is the autonomy file's table header.
		header string
	}{
		{name: "NoRequestAtFull", level: stopclass.LevelFull, requests: map[RoleRequest]bool{}, header: "| Action | full |"},
		{name: "CodeReviewAtHalts", level: stopclass.LevelHalts, requests: map[RoleRequest]bool{RequestCodeReview: true}, header: "| Action | halts |"},
		{name: "DriftAndRowsAtOff", level: stopclass.LevelOff, requests: map[RoleRequest]bool{RequestDriftJudge: true, RequestRowReached: true}, header: "| Action | off |"},
		{name: "NilSeamsReadOffWithEveryRequest", level: stopclass.LevelOff, requests: everyRequest, nilSeams: true, header: "| Action | off |"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "orch", "role.md")
			p := Paths{RolePath: path}
			if !tt.nilSeams {
				p.Autonomy = func() stopclass.Level { return tt.level }
				p.Requests = func() map[RoleRequest]bool { return tt.requests }
			}
			if err := RenderRoleFile(p); err != nil {
				t.Fatal(err)
			}
			role, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			wantUnpointedLine := false
			for request := range requestFiles {
				wantUnpointedLine = wantUnpointedLine || !tt.requests[request]
			}
			if got := strings.Contains(string(role), "that no line above names"); got != wantUnpointedLine {
				t.Errorf("role carries the line for a request mail with no pointer = %v; want %v", got, wantUnpointedLine)
			}
			for name := range orchrole.OnDemand {
				data, err := os.ReadFile(filepath.Join(filepath.Dir(path), name))
				if err != nil {
					t.Errorf("on-demand file %s: %v", name, err)
					continue
				}
				if !strings.HasPrefix(strings.TrimSpace(string(data)), "# ") {
					t.Errorf("on-demand file %s = %q; want it to open with its heading", name, data)
				}
				if strings.Contains(string(data), "{{") {
					t.Errorf("on-demand file %s keeps an unfilled marker", name)
				}
				wantNamed := true
				if request, isRequestFile := requestOfFile[name]; isRequestFile {
					wantNamed = tt.requests[request]
				}
				if named := strings.Contains(string(role), "`"+name+"`"); named != wantNamed {
					t.Errorf("role names %s = %v; want %v", name, named, wantNamed)
				}
				switch name {
				case autonomyRoleFile:
					if !slices.Contains(strings.Split(string(data), "\n"), tt.header) {
						t.Errorf("%s lacks the header %q", name, tt.header)
					}
					if !strings.Contains(string(data), AutonomyTableAt(tt.level)) {
						t.Errorf("%s lacks the table column of level %s", name, tt.level)
					}
				case autonomyLevelsRoleFile:
					if !slices.Contains(strings.Split(string(data), "\n"), "| Action | off | halts | full |") {
						t.Errorf("%s lacks the whole table's header", name)
					}
					if !strings.Contains(string(data), AutonomyTable()) {
						t.Errorf("%s lacks the whole autonomy table", name)
					}
				}
			}
		})
	}
}

//testtiming:keep its covering test TestRenderPointers_MultiLineOverrideFails reaches the same render paths but asserts only the multi-line refusal, not each stencil's one-line shape and named paths
func TestRenderPointers_OneLineNamingTheirPaths(t *testing.T) {
	tiergate.Require(t, 0)
	dir := seedStencils(t)
	cases := []struct {
		name   string
		render func() (string, error)
		want   []string
	}{
		{"start", func() (string, error) { return RenderStartPrompt(dir, testRolePath) }, []string{testRolePath}},
		{"resume", func() (string, error) { return RenderResumePrompt(dir, testRolePath, "/tmp/h/one.md") }, []string{testRolePath, "/tmp/h/one.md"}},
		{"reload", func() (string, error) { return RenderReloadPrompt(dir, testRolePath) }, []string{testRolePath}},
		{"restart asking for a role reread", func() (string, error) { return RenderRestartPrompt(dir, testRolePath, true) }, []string{testRolePath}},
		{"restart", func() (string, error) { return RenderRestartPrompt(dir, testRolePath, false) }, nil},
		{"compact focus", func() (string, error) { return RenderCompactFocus(dir) }, nil},
		{"usage-limit wake", func() (string, error) {
			return RenderUsageLimitWake(dir, time.Date(2026, 10, 28, 14, 0, 0, 0, time.FixedZone("CET", 3600)))
		}, []string{"reset at 2026-10-28 14:00 +01:00", "lym tender revive"}},
		{"usage-limit wake with no reset time", func() (string, error) { return RenderUsageLimitWake(dir, time.Time{}) }, []string{"could not be read", "lym tender revive"}},
		{"exit relaunch of a beam's orch", func() (string, error) { return RenderExitRelaunchNote(dir, "payments") }, []string{"`lym beam stop payments`"}},
		{"exit relaunch of the prime's orch", func() (string, error) { return RenderExitRelaunchNote(dir, "") }, nil},
	}
	for _, c := range cases {
		got, err := c.render()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got == "" || strings.ContainsAny(got, "\r\n") {
			t.Errorf("%s: must be one non-empty line: %q", c.name, got)
		}
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: missing %q: %q", c.name, want, got)
			}
		}
	}
	if got, err := RenderExitRelaunchNote(dir, ""); err != nil || strings.Contains(got, "lym beam stop") {
		t.Errorf("RenderExitRelaunchNote(prime) = %q, %v; want a note naming no beam stop", got, err)
	}
}

//testtiming:keep pins the refusal of a multi-line stencil override naming the stencil, a guard its covering tests do not reach
func TestRenderPointers_MultiLineOverrideFails(t *testing.T) {
	tiergate.Require(t, 0)
	cases := []struct {
		name   string
		render func(dir string) (string, error)
	}{
		{compactStencilName, RenderCompactFocus},
		{startStencilName, func(dir string) (string, error) { return RenderStartPrompt(dir, testRolePath) }},
		{resumeStencilName, func(dir string) (string, error) { return RenderResumePrompt(dir, testRolePath, "/tmp/h/one.md") }},
		{reloadStencilName, func(dir string) (string, error) { return RenderReloadPrompt(dir, testRolePath) }},
		{restartStencilName, func(dir string) (string, error) { return RenderRestartPrompt(dir, testRolePath, true) }},
		{usageLimitWakeStencil, func(dir string) (string, error) { return RenderUsageLimitWake(dir, time.Time{}) }},
		{exitRelaunchStencil, func(dir string) (string, error) { return RenderExitRelaunchNote(dir, "") }},
	}
	for _, c := range cases {
		dir := seedStencils(t)
		if err := os.WriteFile(stencilstore.Path(dir, c.name), []byte("line one {{.role_path}} {{.handoff_path}} {{.note_template_path}}\nline two\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := c.render(dir); err == nil || !strings.Contains(err.Error(), c.name) {
			t.Errorf("%s: want error naming the stencil, got %v", c.name, err)
		}
	}
}
