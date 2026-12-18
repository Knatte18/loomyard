package orchengine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/contracts/orchrole"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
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

//testtiming:keep pins the pointer's one-line shape, and that a pointer carries no autonomy line, with no presence path
func TestWithPresence(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const pointer = "Read the role at /orch/role.md."
	tests := []struct {
		name string
		// presence is the presence the file holds; noPath leaves the presence path empty instead.
		presence slackengine.Presence
		noPath   bool
		want     string
	}{
		{name: "UnderSlack", presence: slackengine.PresenceSlack, want: pointer + presenceLine},
		{name: "UnderTerminal", presence: slackengine.PresenceTerminal, want: pointer},
		{name: "WithNoPresencePath", noPath: true, want: pointer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var p Paths
			if !tt.noPath {
				p.SlackPresencePath = presenceFileIn(t, tt.presence)
			}
			got := WithPresence(p, pointer)
			if got != tt.want {
				t.Errorf("WithPresence = %q, want %q", got, tt.want)
			}
			if strings.Contains(got, "\n") || strings.Contains(strings.ToLower(got), "autonomy") {
				t.Errorf("WithPresence = %q, want one line with no autonomy line", got)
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
// The role points to a request mail's file only while a request that file handles can reach the orch.
// The render carries no autonomy level, and it writes none of the on-demand files an earlier release rendered:
// a stale copy of one left beside the role is deleted.
// Every on-demand file is written beside the role, free of its comment and of unfilled markers.
// The role names each on-demand file that no request owns.
func TestRenderRoleFile_RendersWhatTheWorktreeHasActive(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	requestFiles := map[RoleRequest]string{
		RequestDiscussionReview: "role-review-request.md",
		RequestCodeReview:       "role-review-request.md",
		RequestDriftJudge:       "role-review-request.md",
		RequestRowReached:       "role-row-reached.md",
	}
	requestsOfFile := make(map[string][]RoleRequest, len(requestFiles))
	for request, file := range requestFiles {
		requestsOfFile[file] = append(requestsOfFile[file], request)
	}
	everyRequest := map[RoleRequest]bool{}
	for request := range requestFiles {
		everyRequest[request] = true
	}
	removedFiles := []string{
		"role-autonomy.md", "role-autonomy-levels.md", "role-cold-agents.md",
		"role-record-review.md", "role-code-review.md", "role-drift-judge.md",
	}
	tests := []struct {
		name     string
		requests map[RoleRequest]bool
		// nilSeams leaves the request seam nil, which reads every request on.
		nilSeams bool
	}{
		{name: "NoRequest", requests: map[RoleRequest]bool{}},
		{name: "CodeReview", requests: map[RoleRequest]bool{RequestCodeReview: true}},
		{name: "DriftAndRows", requests: map[RoleRequest]bool{RequestDriftJudge: true, RequestRowReached: true}},
		{name: "NilSeamsReadEveryRequest", requests: everyRequest, nilSeams: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "orch", "role.md")
			p := Paths{RolePath: path}
			if !tt.nilSeams {
				p.Requests = func() map[RoleRequest]bool { return tt.requests }
			}
			for _, name := range removedFiles {
				stale := filepath.Join(filepath.Dir(path), name)
				if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(stale, []byte("# a copy an earlier render left\n"), 0o644); err != nil {
					t.Fatal(err)
				}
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
				if requests, isRequestFile := requestsOfFile[name]; isRequestFile {
					wantNamed = slices.ContainsFunc(requests, func(request RoleRequest) bool { return tt.requests[request] })
				}
				if named := strings.Contains(string(role), "`"+name+"`"); named != wantNamed {
					t.Errorf("role names %s = %v; want %v", name, named, wantNamed)
				}
			}
			for _, name := range removedFiles {
				if _, err := os.Stat(filepath.Join(filepath.Dir(path), name)); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("removed on-demand file %s is still beside the role: %v", name, err)
				}
				if _, kept := orchrole.OnDemand[name]; kept {
					t.Errorf("orchrole.OnDemand still holds %s", name)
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

// TestHubRole_ListsEverySideFileWithItsEvent pins the role a reader of the whole hub sees.
// It points to every request mail's on-demand file, so it carries no line for an unpointed mail,
// and it keeps neither its leading comment nor an unfilled marker.
// Every on-demand file is listed once, in the order the role names them, with an event of one line.
func TestHubRole_ListsEverySideFileWithItsEvent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	role, sideFiles, err := HubRole()
	if err != nil {
		t.Fatalf("HubRole() error = %v", err)
	}
	if strings.Contains(role, "{{") || strings.Contains(role, "<!--") {
		t.Errorf("HubRole() role keeps its leading comment or an unfilled marker:\n%s", role)
	}
	if strings.Contains(role, "that no line above names") {
		t.Errorf("HubRole() role carries the line for a request mail with no pointer; want every request pointed")
	}
	listed := map[string]int{}
	lastIndex := -1
	for _, side := range sideFiles {
		listed[side.Name]++
		if side.Event == "" || strings.ContainsAny(side.Event, "\r\n") {
			t.Errorf("HubRole() side file %s has event %q; want one non-empty line", side.Name, side.Event)
		}
		index := strings.Index(role, "- `"+side.Name+"`:")
		if index <= lastIndex {
			t.Errorf("HubRole() lists %s at role offset %d, after offset %d; want the role's order", side.Name, index, lastIndex)
		}
		lastIndex = index
	}
	for name := range orchrole.OnDemand {
		if listed[name] != 1 {
			t.Errorf("HubRole() lists %s %d times; want once", name, listed[name])
		}
	}
	if len(sideFiles) != len(orchrole.OnDemand) {
		t.Errorf("HubRole() lists %d side files; want one per on-demand file, %d", len(sideFiles), len(orchrole.OnDemand))
	}
}
