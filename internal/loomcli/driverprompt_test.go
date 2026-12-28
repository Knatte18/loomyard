package loomcli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// seededStencils returns a stencils directory holding every shipped stencil.
func seededStencils(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "stencils")
	stencilkit.SeedInto(t, dir)
	return dir
}

func TestDriverPrompt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const runID = "operator-surface"
	const reportPath = "/hub/wt/.lym/shed/operator-surface/drive-report-20260920-120000-cafe.md"
	const escalationRule = "At every escalation"

	cases := []struct {
		name          string
		parent        string
		watched       bool
		removeStencil bool
		want, wantNot []string
		// codex renders the prompt for a launch on the codex engine instead of claude.
		codex bool
	}{
		{
			name:   "carries every marker value",
			parent: "hub:orch",
			want: []string{
				"run `" + runID + "`",
				reportPath,
				"hub:orch",
				// The teardown joins commit and removal by ';', so a failed commit still ends the session.
				"lym loom commit-records; lym reed remove --name driver --detach",
				`lym loom commit-records --park "` + reportPath + `"`,
				"lym loom arbiter " + runID + " --envelope <envelope_path> --report <report_path>",
				escalationRule,
			},
			wantNot: []string{"Never message the parent that the run stopped"},
		},
		{
			name:    "a watched prompt never messages the parent that the run stopped",
			parent:  "hub:orch",
			watched: true,
			want:    []string{"Never message the parent that the run stopped, halted or finished"},
			wantNot: []string{escalationRule},
		},
		{name: "no parent renders the no-parent variant", parent: ""},
		{name: "a codex launch carries the codex edit directive", parent: "", codex: true},
		{name: "unreadable stencil is an error", removeStencil: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := seededStencils(t)
			if tc.removeStencil {
				stencilkit.Remove(t, dir, driverStencilName)
				if _, err := RenderDriverPrompt(dir, tc.parent, runID, reportPath, false, "claude"); err == nil {
					t.Fatalf("RenderDriverPrompt() with %s missing from %s error = nil; want an error", driverStencilName, stencilstore.Path(dir, driverStencilName))
				}
				return
			}

			engine, otherEngine := "claude", "codex"
			if tc.codex {
				engine, otherEngine = "codex", "claude"
			}
			got, err := RenderDriverPrompt(dir, tc.parent, runID, reportPath, tc.watched, engine)
			if err != nil {
				t.Fatalf("RenderDriverPrompt() error = %v; want nil", err)
			}
			directive, err := parentdirective.Directive(dir, tc.parent, false)
			if err != nil {
				t.Fatalf("parentdirective.Directive: %v", err)
			}
			if !strings.Contains(got, directive) {
				t.Errorf("RenderDriverPrompt() does not carry the parent directive %q", directive)
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("RenderDriverPrompt() does not carry %q", want)
				}
			}
			for _, unwanted := range tc.wantNot {
				if strings.Contains(got, unwanted) {
					t.Errorf("RenderDriverPrompt() carries %q", unwanted)
				}
			}
			stencilkit.RequireEditDirectiveOf(t, dir, got, engine, otherEngine)
			if guide := stencilstore.Path(dir, driverGuideStencilName); !strings.Contains(got, guide) {
				t.Errorf("RenderDriverPrompt() does not carry the deployed guide path %q", guide)
			}
			if strings.Contains(got, "{{") {
				t.Errorf("RenderDriverPrompt() left a marker unfilled")
			}
		})
	}
}

func TestDriverWatched(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	self := strconv.Itoa(os.Getpid())
	start, _ := proc.StartTime(os.Getpid())
	cases := []struct {
		name    string
		content *string
		want    bool
	}{
		{"live pid", ptr(self + "\n"), true},
		{"live pid with a scratch directory and a row name", ptr(self + "\n/hub/.lym/batten\nRun-Shed\n"), true},
		{"live pid with its start time", ptr(self + "\n/hub/.lym/batten\nRun-Shed\n" + start + "\n"), true},
		{"a later process under the pid", ptr(self + "\n/hub/.lym/batten\nRun-Shed\n1\n"), false},
		// A pid beyond any pid_max is never alive.
		{"dead pid", ptr("2147483000\n"), false},
		{"garbage", ptr("not a pid\n"), false},
		{"absent marker", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			marker := filepath.Join(t.TempDir(), "batten-watched")
			if tc.content != nil {
				if err := os.WriteFile(marker, []byte(*tc.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := driverWatched(marker); got != tc.want {
				t.Errorf("driverWatched() = %v; want %v", got, tc.want)
			}
		})
	}
}

// ptr returns a pointer to a copy of s.
func ptr(s string) *string { return &s }
