// beammodes_test.go pins how a render reads the beam modes through the installed reader.

package boardengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRenderToDisk_ShowsTheAccounts pins where the README and board.html show an account.
// A running task the modes hold an account for shows it in its entry table's Account column:
// the hub letter and the account number, or the number alone when no hub letter maps to it.
// A task, note or done plain project the modes lack shows no account, whatever its own account field names.
// An open plain project shows its own in its facts line.
// The root's own account and its tasks' account show in the Settings table.
// board-data.js carries each entry's account, and board.html shows it.
func TestRenderToDisk_ShowsTheAccounts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	done := boardengine.StatusDone
	tasks := []boardengine.Task{
		{ID: 0, Handle: "T1", Slug: "acct-task", Title: "Acct task", Kind: boardengine.KindTask, Labels: []string{"enhancement"}, Account: "B"},
		{ID: 1, Handle: "P1", Slug: "grouping", Title: "Grouping", Kind: boardengine.KindProject, Account: "auto"},
		{ID: 2, Handle: "N1", Slug: "acct-note", Title: "Acct note", Kind: boardengine.KindNote, Labels: []string{"enhancement"}, Account: "E"},
		{ID: 3, Handle: "P2", Slug: "done-group", Title: "Done group", Kind: boardengine.KindProject, Status: &done, Account: "F"},
		{ID: 4, Handle: "T2", Slug: "running-task", Title: "Running task", Kind: boardengine.KindTask, Labels: []string{"enhancement"}, Account: "auto"},
		{ID: 5, Handle: "T3", Slug: "unlettered-task", Title: "Unlettered task", Kind: boardengine.KindTask, Labels: []string{"enhancement"}},
	}
	rootSet := func(value string) boardengine.SettingValue {
		return boardengine.SettingValue{Value: value, SetBy: boardengine.RootSubject}
	}
	reader := func(string, []string) (boardengine.BeamModes, error) {
		return boardengine.BeamModes{
			Machine: "box",
			Root: boardengine.BeamMode{Autonomy: rootSet("off"), PullRequest: rootSet("merge"), WindowPlacement: rootSet("same"),
				MaxRuns: rootSet("3"), Account: rootSet("A"), TaskAccount: rootSet("C")},
			Hub: boardengine.HubSettings{MaxRuns: rootSet("4")},
			Accounts: map[string]boardengine.ListedAccount{
				"running-task":    {Number: 1, Letter: "A"},
				"unlettered-task": {Number: 3},
			},
		}, nil
	}
	dir := t.TempDir()
	out := boardengine.Outputs{Readme: "README.md", DesignPrefix: "proposal-", BeamModes: reader}
	if err := boardengine.RenderToDisk(dir, tasks, "", nil, out, renderTime); err != nil {
		t.Fatalf("RenderToDisk() = %v; want nil", err)
	}
	readme, err := os.ReadFile(filepath.Join(dir, "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	tests := []struct {
		name   string
		text   string
		absent bool
	}{
		{name: "EntryTableAccountColumn", text: "| Account | Age<br>Revised | Labels |"},
		{name: "RunningTaskShowsTheLetterAndTheNumber", text: "| `A [1]` |"},
		{name: "RunningTaskWithNoHubLetterShowsTheNumber", text: "| `[3]` |"},
		{name: "TaskOwnAccountFieldIsNotShown", text: "| `B` |", absent: true},
		{name: "NoteOwnAccountFieldIsNotShown", text: "| `E` |", absent: true},
		{name: "DonePlainProjectOwnAccountFieldIsNotShown", text: "| `F` |", absent: true},
		{name: "RunningTaskSettingIsNotShown", text: "`auto` |", absent: true},
		{name: "PlainProjectFactsLine", text: "Account `auto`"},
		{name: "SettingsTableAccountColumns", text: "| Max runs | Account | Tasks' account | Hub max runs |"},
		{name: "RootAccountCells", text: "| **3** | **A** | **C** | `4` |"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if strings.Contains(string(readme), tt.text) == tt.absent {
				t.Errorf("README.md = %q; holds %q = %v, want %v", readme, tt.text, tt.absent, !tt.absent)
			}
		})
	}
	data, err := os.ReadFile(filepath.Join(dir, boardengine.BoardDataFile))
	if err != nil {
		t.Fatalf("read %s: %v", boardengine.BoardDataFile, err)
	}
	for _, want := range []string{`"slug":"running-task"`, `"account":"A [1]"`, `"account":"[3]"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("%s = %q; want it to hold %q", boardengine.BoardDataFile, data, want)
		}
	}
	if strings.Contains(string(data), `"account":"B"`) {
		t.Errorf("%s = %q; want no entry's own account field as its account", boardengine.BoardDataFile, data)
	}
	if page := string(boardengine.ViewerPage()); !strings.Contains(page, "entry.account") {
		t.Errorf("ViewerPage() does not show entry.account; want board.html to show each entry's account")
	}
}

// TestRenderToDisk_ShowsTheHubSettingsRows pins the hub settings table's intake and farm rows.
// The intake row shows the interval and the triage wait as the prime resolves them, and whether intake runs on its own.
// It runs on its own only while the root's autonomy is full.
// The farm row shows off or the root's beam.gate_host, with the place that set it.
func TestRenderToDisk_ShowsTheHubSettingsRows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		autonomy string
		farm     boardengine.SettingValue
		want     string
	}{
		{"IntakeUnderFull", "full", boardengine.SettingValue{}, "| Intake | every `60` min, triage wait `24` h; automatic, since the root's autonomy is full |"},
		{"IntakeUnderHalts", "halts", boardengine.SettingValue{}, "| Intake | every `60` min, triage wait `24` h; on the operator's word |"},
		{"IntakeUnderNoLevel", "on", boardengine.SettingValue{}, "| Intake | every `60` min, triage wait `24` h; on the operator's word |"},
		{"FarmDisabledByDefault", "off", boardengine.SettingValue{Value: "off"}, "| Farm | _off_ (default) |"},
		{"FarmDisabledOnThisMachine", "off", boardengine.SettingValue{Value: "off", SetBy: boardengine.MachineSubject}, "| Farm | _off_ (machine) |"},
		{"FarmEnabledShowsTheRootsGateHost", "off", boardengine.SettingValue{Value: "farm-first", SetBy: boardengine.RootSubject}, "| Farm | **farm-first** |"},
		{"FarmEnabledShowsTheTemplatesGateHost", "off", boardengine.SettingValue{Value: "auto"}, "| Farm | _auto_ (default) |"},
		{"FarmNotRead", "off", boardengine.SettingValue{Unread: true}, "| Farm | not read |"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reader := func(string, []string) (boardengine.BeamModes, error) {
				return boardengine.BeamModes{
					Root: boardengine.BeamMode{Autonomy: boardengine.SettingValue{Value: tt.autonomy, SetBy: boardengine.RootSubject}},
					Hub: boardengine.HubSettings{
						Farm:              tt.farm,
						IntakeIntervalMin: boardengine.SettingValue{Value: "60"},
						TriageWaitH:       boardengine.SettingValue{Value: "24"},
					},
				}, nil
			}
			dir := t.TempDir()
			out := boardengine.Outputs{Readme: "README.md", DesignPrefix: "proposal-", BeamModes: reader}
			if err := boardengine.RenderToDisk(dir, nil, "", nil, out, renderTime); err != nil {
				t.Fatalf("RenderToDisk() = %v; want nil", err)
			}
			readme, err := os.ReadFile(filepath.Join(dir, "README.md"))
			if err != nil {
				t.Fatalf("read README.md: %v", err)
			}
			if !strings.Contains(string(readme), tt.want) {
				t.Errorf("README.md = %q; want it to hold %q", readme, tt.want)
			}
		})
	}
}

// TestRenderToDisk_ReadsTheInstalledBeamModes pins that a render asks the installed reader for the open beams alone.
// A done beam and a plain project are left out.
// It pins that a reader's failure still renders the README.
// It installs the process-wide reader, so it does not run in parallel.
func TestRenderToDisk_ReadsTheInstalledBeamModes(t *testing.T) {
	tiergate.Require(t, 0)
	done := boardengine.StatusDone
	tasks := []boardengine.Task{
		{ID: 0, Handle: "P1", Slug: "beam-a", Title: "Beam A", Kind: boardengine.KindProject, Beam: true},
		{ID: 1, Handle: "P2", Slug: "beam-b", Title: "Beam B", Kind: boardengine.KindProject, Beam: true},
		{ID: 2, Handle: "P3", Slug: "beam-done", Title: "Beam done", Kind: boardengine.KindProject, Beam: true, Status: &done},
		{ID: 3, Handle: "P4", Slug: "grouping", Title: "Grouping", Kind: boardengine.KindProject},
	}
	tests := []struct {
		name string
		// readErr is the reader's error, nil for a read that answers.
		readErr error
		// wantCells are the triage cells the README holds for the root, none for a failed read.
		wantCells []string
	}{
		{name: "a read that answers", wantCells: []string{"**immediate**", "**bug,enhancement**"}},
		{name: "a failed read", readErr: errors.New("no prime")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotBeams []string
			boardengine.InstallBeamModeReader(func(boardDir string, beams []string) (boardengine.BeamModes, error) {
				gotBeams = beams
				root := boardengine.BeamMode{
					TriageCadence: boardengine.SettingValue{Value: "immediate", SetBy: boardengine.RootSubject},
					TriageTypes:   boardengine.SettingValue{Value: "bug,enhancement", SetBy: boardengine.RootSubject},
				}
				return boardengine.BeamModes{Root: root, Beams: map[string]boardengine.BeamMode{}}, tt.readErr
			})
			t.Cleanup(func() { boardengine.InstallBeamModeReader(nil) })

			dir := t.TempDir()
			out := boardengine.Config{Readme: "README.md", DesignPrefix: "proposal-"}.Outputs()
			if err := boardengine.RenderToDisk(dir, tasks, "", nil, out, renderTime); err != nil {
				t.Fatalf("RenderToDisk() = %v; want nil", err)
			}
			if want := []string{"beam-a", "beam-b"}; !slices.Equal(gotBeams, want) {
				t.Errorf("reader beams = %v; want %v", gotBeams, want)
			}
			readme, err := os.ReadFile(filepath.Join(dir, "README.md"))
			if err != nil {
				t.Fatalf("read README.md = %v; want the rendered README", err)
			}
			for _, cell := range tt.wantCells {
				if !strings.Contains(string(readme), cell) {
					t.Errorf("README.md = %q; want it to hold the triage cell %q", readme, cell)
				}
			}
		})
	}
}
