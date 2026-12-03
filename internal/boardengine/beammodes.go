// beammodes.go holds the settings the board files show:
// the types a reader answers in, the process-wide reader the lym root installs,
// and the README's Settings section and the mode lines a render writes.

package boardengine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/durfmt"
	"github.com/Knatte18/loomyard/internal/logger"
)

// BeamModes is how the root and each open beam run their members, as their runs resolve it on this machine,
// and the settings the hub holds once for every beam.
type BeamModes struct {
	// Machine names the machine the settings were read on, empty when its name did not read.
	Machine string
	// Root holds the root's settings, read from the prime's worktree; its landing facts stay empty.
	Root BeamMode
	// Beams holds each beam's settings and landing facts by slug.
	// A beam whose worktree is not on this machine, or could not be looked up, is absent.
	// The board files say the settings of an open absent beam were not read.
	Beams map[string]BeamMode
	// Hub holds the settings the hub holds once for every beam.
	Hub HubSettings
	// Accounts holds the account each running task runs on, by slug, as its account cell shows it.
	// An entry it lacks shows no account.
	Accounts map[string]ListedAccount
}

// BeamMode is how one beam, or the root, runs its members.
type BeamMode struct {
	// Autonomy is the members' beam.autonomy level as the board shows it: off, on or full.
	Autonomy SettingValue
	// PullRequest is beam.pull_request as it resolves for the members.
	PullRequest SettingValue
	// WindowPlacement is the window mode in force for the members' terminal windows: off, same or next.
	// Where beam.window_placement resolves to "", it is this machine's desktop.window_placement, set by MachineSubject.
	WindowPlacement SettingValue
	// MaxRuns is beam.max_runs, the most runs the worktree drives at once, as the worktree's own config resolves it.
	MaxRuns SettingValue
	// Account is beam.account as it resolves for the root or the beam itself: auto or a hub letter.
	// An older build's account number 1 to 26 stays in decimal and reads as the letter at that position.
	// An older build's `default` reads as auto.
	Account SettingValue
	// TaskAccount is the account the tasks directly below the root or the beam run under:
	// the nearest beam.task_account, else the nearest beam.account, in Account's forms.
	TaskAccount SettingValue
	// ParentBranch is the branch the beam lands on.
	// It is empty when the beam's origin record is not on this machine or did not read.
	ParentBranch string
	// PullRequestNumber and PullRequestURL name the beam's own recorded pull request.
	// The number is 0 when none is recorded or the record did not read.
	PullRequestNumber int
	PullRequestURL    string
}

// settings returns the mode's settings in the order the board files show them, the order of settingLabels.
func (m BeamMode) settings() []SettingValue {
	return []SettingValue{m.Autonomy, m.PullRequest, m.WindowPlacement, m.MaxRuns, m.Account, m.TaskAccount}
}

// HubSettings are the settings the hub holds once for every beam, as read on this machine.
type HubSettings struct {
	// GateSlots is gate.slots, how many gate runs the hub executes at once, this machine's override included.
	GateSlots SettingValue
	// MaxRuns is beam.hub_max_runs, the most runs the dobbies of the prime and every beam drive at once on this machine.
	MaxRuns SettingValue
	// DefaultProfiles maps each recipe to the run profile a task of it takes when it names none.
	DefaultProfiles map[string]string
	// DefaultProfilesUnread reports that the run profiles did not read.
	DefaultProfilesUnread bool
	// Farm is whether the hub sends gate tier runs to a farm, and this machine's farm listener when it does.
	Farm SettingValue
	// IntakeIntervalMin is beam.intake_interval_min and TriageWaitH is beam.triage_wait_h, as the prime resolves them.
	IntakeIntervalMin SettingValue
	TriageWaitH       SettingValue
	// Accounts are the accounts registered for the hub on this machine and their latest usage.
	Accounts HubAccounts
}

// HubAccounts are the accounts an engine keeps for the hub on the machine the settings were read on.
type HubAccounts struct {
	// Accounts holds each of the hub's registered accounts.
	Accounts []HubAccount
	// Next names the account a fresh session that lets the engine pick would run under now, empty when none would.
	Next string
	// NextReason says why Next is the pick, or why no account would be; empty when no account is registered.
	NextReason string
	// Warnings each name a fault in the accounts' setup and its way forward.
	Warnings []string
	// Unread reports that the accounts did not read.
	Unread bool
}

// HubAccount is one account, the usage its sessions last reported and the forecast of each window.
type HubAccount struct {
	// Name is the account as the board files name it: its hub letters and its number.
	Name string
	// BlockedUntil is when a usage limit's block of the account ends, the zero time while none blocks it.
	BlockedUntil time.Time
	// Windows holds each usage window of the account, whether or not it was reported.
	Windows []HubAccountWindow
}

// HubAccountWindow is one usage window of an account.
type HubAccountWindow struct {
	// Label names the window briefly.
	Label string
	// Read reports that a reading of the window is stored; without one the reading's fields are zero.
	Read bool
	// Absent reports that the account reported other windows but never this one, so its plan has no such window.
	Absent bool
	// Stale reports that the reading is older than the window's length.
	Stale bool
	// UsedPercentage is the share of the window's allowance used at the reading.
	UsedPercentage float64
	// ResetsAt is when the window resets.
	ResetsAt time.Time
	// ReadAt is when the reading was taken, the zero time when that is not known.
	ReadAt time.Time
	// Forecast is the percentage the window reaches at its horizon at the account's current burn; 0 for an absent window.
	Forecast float64
}

// SettingValue is one resolved setting and the place whose own files set it.
type SettingValue struct {
	Value string
	// SetBy is the slug of the worktree whose own files set Value.
	// RootSubject stands for the prime.
	// MachineSubject stands for this machine's own config.
	// It is empty when no worktree sets it, so a default decides: the template, or for beam.max_runs the hub's default file.
	SetBy string
	// Unread reports that the value did not read, so the board files say so in its place.
	Unread bool
}

// MachineSubject is the SetBy of a value this machine's own config decides.
// Its parentheses are no slug's characters, so it never names a worktree.
const MachineSubject = "(machine)"

// BeamModeReader reads the BeamModes of the root and of the beams named, for the hub whose board directory is boardDir.
type BeamModeReader func(boardDir string, beams []string) (BeamModes, error)

// installedBeamModeReader holds the reader Config.Outputs hands every render, nil while none is installed.
var installedBeamModeReader atomic.Pointer[BeamModeReader]

// InstallBeamModeReader makes reader the one every board render of this process reads the beam modes through.
// With none installed, a render shows no Settings section and no mode line.
func InstallBeamModeReader(reader BeamModeReader) {
	installedBeamModeReader.Store(&reader)
}

// installedReader returns the installed reader, or nil when none is.
func installedReader() BeamModeReader {
	if reader := installedBeamModeReader.Load(); reader != nil {
		return *reader
	}
	return nil
}

// readBeamModes reads the modes of the root and of the open beams among tasks through out's reader.
// It returns nil when out has no reader or the read fails, which it logs,
// so the render shows no Settings section and no mode line.
func readBeamModes(boardPath string, tasks []Task, out Outputs) *BeamModes {
	if out.BeamModes == nil {
		return nil
	}
	var beams []string
	for _, t := range tasks {
		if t.Kind == KindProject && t.Beam && !isDone(t) {
			beams = append(beams, t.Slug)
		}
	}
	modes, err := out.BeamModes(boardPath, beams)
	if err != nil {
		logger.Warn("boardengine: the beam modes did not read, rendering the board without them", "path", boardPath, "error", err)
		return nil
	}
	return &modes
}

// The labels of the settings and the landing facts the board files show.
const (
	autonomyLabel        = "Autonomy"
	pullRequestLabel     = "PR setting"
	windowLabel          = "Window"
	maxRunsLabel         = "Max runs"
	accountLabel         = "Account"
	taskAccountLabel     = "Tasks' account"
	parentBranchLabel    = "Parent branch"
	beamPRLabel          = "Beam PR"
	gateSlotsLabel       = "Gate slots"
	hubMaxRunsLabel      = "Hub max runs"
	defaultRecipeLabel   = "Default recipe"
	defaultProfilesLabel = "Default profiles"
	farmLabel            = "Farm"
	intakeLabel          = "Intake"
	accountsLabel        = "Accounts"
	nextAccountLabel     = "Fresh session's account"
	warningLabel         = "Warning"
)

// AutonomyFullText is the autonomy value the board files show for beam.autonomy full.
const AutonomyFullText = "full"

// The texts of the intake row saying whether intake runs on its own.
const (
	// intakeAutomaticText says the prime's dobby starts the intake agent on its timer.
	intakeAutomaticText = "automatic, since the root's autonomy is full"
	// intakeManualText says intake runs only when the operator asks.
	intakeManualText = "on the operator's word"
)

// The columns of the hub settings table.
const (
	columnHubSetting = "Hub setting"
	columnValue      = "Value"
)

// resetTimeLayout formats when an account's usage window resets.
const resetTimeLayout = "Jan 2 15:04 UTC"

// settingLabels label a BeamMode's settings, in the order its settings method returns them.
var settingLabels = []string{autonomyLabel, pullRequestLabel, windowLabel, maxRunsLabel, accountLabel, taskAccountLabel}

// settingsHeading is the heading of the README's Settings section.
const settingsHeading = "Settings"

// columnBeam heads the Settings table's column naming the root or the beam a row holds.
const columnBeam = "Beam"

// The texts that name where an inherited value comes from.
const (
	// defaultSourceText names a value no worktree sets, which a default decides.
	defaultSourceText = "default"
	// machineSourceText names this machine's own config.
	machineSourceText = "machine"
)

// The texts the board files show in place of a setting that did not read.
const (
	// unreadText stands in a cell or after a label whose value did not read.
	unreadText = "not read"
	// unreadBeamText stands in each Settings cell holding an open beam's own setting when its settings were not read.
	// A beam whose worktree is on another machine is one such beam.
	unreadBeamText = "not read on this machine"
	// unreadModesText is the mode line of an open beam's board file when its settings were not read.
	unreadModesText = "Settings not read on this machine"
	// unnamedMachineText names the machine the settings were read on when its name did not read.
	unnamedMachineText = "a machine whose name did not read"
	// noProfilesText follows the default profiles label when the hub names none.
	noProfilesText = "none"
	// noAccountText stands for the account a fresh session gets when none would.
	noAccountText = "none"
	// unreportedWindowText follows the label of a usage window the account has not reported.
	unreportedWindowText = "not reported"
	// absentWindowText follows the label of a usage window the account's plan lacks.
	absentWindowText = "absent"
	// staleReadingText marks a window's reading older than the window.
	staleReadingText = "stale"
	// blockedText leads the time a usage limit blocks an account until.
	blockedText = "blocked until"
)

// settingsSection is the README's Settings section and the blank line after it, empty when the render has no modes.
// It names the machine the settings were read on, since a machine's own layers decide some of them.
// Its table holds a row for each open beam and for the root, in the order their README sections stand.
// Each row ends in the hub's max runs, the same in every row, a beam not read on this machine included.
// A second table under it holds the other settings the hub holds once and the hub's accounts registered on this machine.
func (b boardView) settingsSection() []string {
	if b.modes == nil {
		return nil
	}
	lines := []string{heading(readmeSectionLevel, settingsHeading), "", "As read on " + b.machineText() + ".", ""}
	header := append(append([]string{columnBeam}, settingLabels...), hubMaxRunsLabel)
	lines = append(lines, tableRow(header), tableRow(slices.Repeat([]string{"---"}, len(header))))
	hubMaxRuns := unreadText
	if !b.modes.Hub.MaxRuns.Unread {
		hubMaxRuns = codeSpan(b.modes.Hub.MaxRuns.Value)
	}
	for _, project := range append(b.openBeams(rootProject), rootProject) {
		row := append([]string{cellText(project.Handle)}, b.settingCells(project)...)
		lines = append(lines, tableRow(append(row, hubMaxRuns)))
	}
	return append(append(lines, ""), b.hubSettingsTable()...)
}

// machineText names the machine the settings were read on: its name in a code span, or a statement that it did not read.
func (b boardView) machineText() string {
	if b.modes.Machine == "" {
		return unnamedMachineText
	}
	return codeSpan(b.modes.Machine)
}

// openBeams returns the open beams under project, depth first in the order the README's sections stand.
func (b boardView) openBeams(project Task) []Task {
	var beams []Task
	for _, child := range b.childProjects(project) {
		if child.Beam {
			beams = append(beams, child.Task)
		}
		beams = append(beams, b.openBeams(child.Task)...)
	}
	return beams
}

// beamMode returns the settings of project, the root or a beam, and the slug its own values are set by.
// found is false for a beam the modes do not hold.
func (b boardView) beamMode(project Task) (mode BeamMode, own string, found bool) {
	if project.Slug == "" {
		return b.modes.Root, RootSubject, true
	}
	mode, found = b.modes.Beams[project.Slug]
	return mode, project.Slug, found
}

// settingCells are the Settings table's cells of project, the root or an open beam, one per setting label.
func (b boardView) settingCells(project Task) []string {
	mode, own, found := b.beamMode(project)
	if !found {
		return slices.Repeat([]string{unreadBeamText}, len(settingLabels))
	}
	var cells []string
	for _, setting := range mode.settings() {
		cells = append(cells, b.settingText(setting, own))
	}
	return cells
}

// hubSettingsTable is the hub settings table under the beams' table, and the blank line after it.
// Its rows are the gate slots, the farm, the intake, the default recipe and each recipe's default run profile.
// A row follows for each of the hub's accounts registered on this machine.
// One row names the account a fresh session gets, and one row follows for each warning about the accounts.
func (b boardView) hubSettingsTable() []string {
	hub := b.modes.Hub
	slots := unreadText
	if !hub.GateSlots.Unread {
		slots = codeSpan(hub.GateSlots.Value)
	}
	farm := unreadText
	if !hub.Farm.Unread {
		farm = cellText(hub.Farm.Value)
	}
	rows := [][]string{
		{gateSlotsLabel, slots},
		{farmLabel, farm},
		{intakeLabel, b.intakeText()},
		{defaultRecipeLabel, codeSpan(b.out.DefaultRecipe)},
		{defaultProfilesLabel, b.defaultProfilesText()},
	}
	rows = append(rows, b.accountRows()...)
	lines := []string{tableRow([]string{columnHubSetting, columnValue}), tableRow([]string{"---", "---"})}
	for _, row := range rows {
		lines = append(lines, tableRow(row))
	}
	return append(lines, "")
}

// intakeText is the intake row's value.
// It shows the minutes between two issue listings and the hours a bug note waits for triage.
// It also shows whether intake runs on its own, which it does while the root's autonomy is full.
func (b boardView) intakeText() string {
	hub := b.modes.Hub
	interval, wait, mode := "interval "+unreadText, "triage wait "+unreadText, intakeManualText
	if !hub.IntakeIntervalMin.Unread {
		interval = "every " + codeSpan(hub.IntakeIntervalMin.Value) + " min"
	}
	if !hub.TriageWaitH.Unread {
		wait = "triage wait " + codeSpan(hub.TriageWaitH.Value) + " h"
	}
	switch root := b.modes.Root.Autonomy; {
	case root.Unread:
		mode = "automatic intake " + unreadText
	case root.Value == AutonomyFullText:
		mode = intakeAutomaticText
	}
	return interval + ", " + wait + "; " + mode
}

// defaultProfilesText names each recipe's default run profile, by recipe name.
func (b boardView) defaultProfilesText() string {
	hub := b.modes.Hub
	if hub.DefaultProfilesUnread {
		return unreadText
	}
	var named []string
	for _, recipe := range slices.Sorted(maps.Keys(hub.DefaultProfiles)) {
		named = append(named, cellText(recipe)+" "+codeSpan(hub.DefaultProfiles[recipe]))
	}
	if len(named) == 0 {
		return noProfilesText
	}
	return strings.Join(named, ", ")
}

// accountRows are the hub settings table's rows of the hub's accounts registered on this machine:
// one per line of each account's usage, the account named in its first row only,
// then one naming the account a fresh session gets and why, and one per warning.
// Accounts that did not read show one row saying so.
func (b boardView) accountRows() [][]string {
	accounts := b.modes.Hub.Accounts
	if accounts.Unread {
		return [][]string{{accountsLabel, unreadText}}
	}
	var rows [][]string
	for _, account := range accounts.Accounts {
		name := codeSpan(account.Name)
		for _, line := range AccountUsageLines(account, b.now) {
			rows = append(rows, []string{name, cellText(line)})
			name = ""
		}
	}
	if accounts.NextReason != "" {
		next := noAccountText
		if accounts.Next != "" {
			next = codeSpan(accounts.Next)
		}
		rows = append(rows, []string{nextAccountLabel, next + ": " + cellText(accounts.NextReason)})
	}
	for _, warning := range accounts.Warnings {
		rows = append(rows, []string{warningLabel, cellText(warning)})
	}
	return rows
}

// AccountUsageLines is account's usage at now as plain text lines, without the account's name:
// a line for an active usage limit's block, then one line per window led by the window's label.
// A read window's line gives its use, the age of the reading, whether the reading is stale, the forecast,
// and the time left to its reset with the reset's date and time.
// A window the account's plan lacks, or one the account has not reported, is named as such.
func AccountUsageLines(account HubAccount, now time.Time) []string {
	var lines []string
	if !account.BlockedUntil.IsZero() {
		lines = append(lines, blockedText+" "+account.BlockedUntil.UTC().Format(resetTimeLayout))
	}
	for _, window := range account.Windows {
		lines = append(lines, window.Label+"  "+accountWindowText(window, now))
	}
	return lines
}

// accountWindowText is window's usage at now, as its line shows it after the window's label.
func accountWindowText(window HubAccountWindow, now time.Time) string {
	switch {
	case window.Absent:
		return absentWindowText
	case !window.Read:
		return unreportedWindowText
	}
	parts := []string{fmt.Sprintf("%g%%", window.UsedPercentage)}
	if !window.ReadAt.IsZero() {
		parts = append(parts, "read "+durfmt.FormatTwoUnits(now.Sub(window.ReadAt))+" ago")
	}
	if window.Stale {
		parts = append(parts, staleReadingText)
	}
	reset := "resets in " + durfmt.FormatTwoUnits(window.ResetsAt.Sub(now)) + " (" + window.ResetsAt.UTC().Format(resetTimeLayout) + ")"
	parts = append(parts, fmt.Sprintf("forecast %.0f%%", window.Forecast), reset)
	return strings.Join(parts, " · ")
}

// modeLines are project's mode line and the blank line after it, for the root or an open beam.
// The line names a beam's parent branch and links its recorded pull request.
// With withSettings, as a board file's header carries it, the line leads with the project's settings.
// A board file's header of an open beam the modes do not hold says its settings were not read.
// They are empty for any other project, for a line with nothing to show and for a render with no modes.
func (b boardView) modeLines(project Task, withSettings bool) []string {
	if b.modes == nil || (project.Slug != "" && !project.Beam) {
		return nil
	}
	mode, own, found := b.beamMode(project)
	if !found {
		if isDone(project) || !withSettings {
			return nil
		}
		return []string{unreadModesText, ""}
	}
	var parts []string
	if withSettings {
		for i, setting := range mode.settings() {
			parts = append(parts, settingLabels[i]+" "+b.settingText(setting, own))
		}
	}
	if mode.ParentBranch != "" {
		parts = append(parts, parentBranchLabel+" "+codeSpan(mode.ParentBranch))
	}
	if mode.PullRequestNumber > 0 {
		parts = append(parts, fmt.Sprintf("%s [#%d](%s)", beamPRLabel, mode.PullRequestNumber, mode.PullRequestURL))
	}
	if len(parts) == 0 {
		return nil
	}
	return []string{strings.Join(parts, " · "), ""}
}

// settingText is setting's value as a cell or mode line shows it:
// bold when own set it, else italic with the place it is inherited from in brackets.
// A value that did not read says so.
func (b boardView) settingText(setting SettingValue, own string) string {
	if setting.Unread {
		return unreadText
	}
	if setting.SetBy == own {
		return "**" + cellText(setting.Value) + "**"
	}
	return "_" + cellText(setting.Value) + "_ (" + b.sourceText(setting.SetBy) + ")"
}

// sourceText names the place setBy as an inherited value's source.
// That is a project's handle, the root's P0 or this machine's config.
// A worktree with no handle on the board is named by its slug.
// An empty setBy names a default.
func (b boardView) sourceText(setBy string) string {
	switch setBy {
	case "":
		return defaultSourceText
	case RootSubject:
		return rootProject.Handle
	case MachineSubject:
		return machineSourceText
	}
	if entry, found := b.bySlug[setBy]; found && entry.Handle != "" {
		return cellText(entry.Handle)
	}
	return codeSpan(setBy)
}
