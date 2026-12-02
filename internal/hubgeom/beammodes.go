// beammodes.go reads the settings the board files show.
// They are the settings of the root and each beam, with the place that set each, and the settings the hub holds once.
// Each beam also has its parent branch and pull request.

package hubgeom

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/desktophook"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// autonomyTexts are the autonomy values the board files show, by beam.autonomy level.
var autonomyTexts = map[dobbyengine.AutonomyLevel]string{
	dobbyengine.AutonomyOff:  "off",
	dobbyengine.AutonomyOn:   "on",
	dobbyengine.AutonomyFull: boardengine.AutonomyFullText,
}

// errBeamWorktreeAbsent marks a beam whose worktree is not on this machine, which a hub that spans machines expects.
var errBeamWorktreeAbsent = errors.New("the beam's worktree is not on this machine")

// BoardSettingKeys returns the config keys whose values the board's settings show, by module.
// Each names a top-level key of its module's file, so a write to it or below it changes what the board shows.
func BoardSettingKeys() map[string][]string {
	return map[string][]string{
		dobbyengine.ConfigSpec().Name: {
			dobbyengine.AutonomyKey, dobbyengine.PullRequestKey, dobbyengine.WindowPlacementKey, dobbyengine.MaxRunsKey,
			dobbyengine.HubMaxRunsKey, dobbyengine.AccountKey, dobbyengine.TaskAccountKey,
			dobbyengine.IntakeIntervalMinKey, dobbyengine.TriageWaitHKey,
		},
		desktophook.ConfigSpec().Name: {desktophook.WindowPlacementKey},
		gateslot.ConfigSpec().Name:    {gateslot.SlotsKey, gateslot.FarmKey},
		boardengine.ConfigSpec().Name: {boardengine.DefaultRecipeKey},
		runprofile.ModuleName:         {runprofile.DefaultsEntry},
	}
}

// BeamModes reads the settings of the root and of each beam named, for the hub whose board directory is boardDir.
// It also reads the settings the hub holds once, the accounts registered on this machine and the name of this machine.
// It reads the account each open task and note uses too, through ListedAccounts.
// A board that does not read leaves them out.
// Each per-task setting is read as the runs read it, through TaskSettingChain and the per-task lookup.
// beam.max_runs is read through the worktree's own config stack, and the hub's settings through the prime's.
// A beam is left out only when its worktree is absent on this machine or, with a warning, cannot be looked up.
// A setting that does not read is marked unread with a warning, so it costs only its own cell.
// The one wider cost is beam.max_runs, read by loading the worktree's whole beam.yaml:
// a value that load refuses marks it unread too.
// A parent branch or pull request whose record does not read stays empty, with a warning.
// A prime that does not resolve is an error.
func BeamModes(boardDir string, beams []string) (boardengine.BeamModes, error) {
	prime, err := primeOfBoard(boardDir)
	if err != nil {
		return boardengine.BeamModes{}, err
	}
	primeDirs := fabricengine.ConfigDirs(prime)
	desktop := readDesktopPlacement(primeDirs)
	modes := boardengine.BeamModes{
		Machine: readMachineName(),
		Root:    readRootMode(prime, desktop),
		Beams:   make(map[string]boardengine.BeamMode, len(beams)),
		Hub:     readHubSettings(primeDirs),
	}
	modes.Hub.Accounts = readAccounts(prime)
	modes.Accounts = readEntryAccounts(prime, boardDir)
	for _, slug := range beams {
		mode, err := readBeamMode(prime, slug, desktop)
		if errors.Is(err, errBeamWorktreeAbsent) {
			logger.Info("hubgeom: leaving a beam out of the board files' modes", "beam", slug, "reason", err)
			continue
		}
		if err != nil {
			logger.Warn("hubgeom: the beam's modes did not read, leaving them out of the board files", "beam", slug, "error", err)
			continue
		}
		modes.Beams[slug] = mode
	}
	return modes, nil
}

// primeOfBoard returns the Location of the prime of the hub whose board directory is boardDir.
// The Bolt checkout is a worktree of the records repository, whose main worktree is the prime's records sibling,
// so the prime is the worktree that sibling belongs to.
// It spawns git only for a records repository whose refs are not files.
func primeOfBoard(boardDir string) (*lymcwd.Location, error) {
	worktrees, err := fabricengine.List(boardDir)
	if err != nil {
		return nil, fmt.Errorf("hubgeom: list the records worktrees from the board at %s: %w", boardDir, err)
	}
	// The main worktree comes first; the porcelain listing spells its path with forward slashes.
	recordsMain := filepath.FromSlash(worktrees[0].Path)
	prime, err := lymcwd.ResolveWithin(recordsMain)
	if err != nil {
		return nil, fmt.Errorf("hubgeom: resolve the prime from its records worktree %s: %w", recordsMain, err)
	}
	if filepath.Clean(prime.WorktreePath()) == filepath.Clean(recordsMain) {
		return nil, fmt.Errorf("hubgeom: the records worktree %s belongs to no worktree beside it, so the prime does not resolve", recordsMain)
	}
	return prime, nil
}

// readRootMode reads the root's settings, its per-task ones from the prime's worktree alone.
func readRootMode(prime *lymcwd.Location, desktop boardengine.SettingValue) boardengine.BeamMode {
	mode := readTaskSettings(prime, "", desktop)
	mode.MaxRuns = readMaxRuns(prime, boardengine.RootSubject)
	return mode
}

// readTaskSettings reads the per-task settings of the beam slug up its project chain, the prime's for an empty slug.
// A chain that does not build marks each of them unread with a warning.
func readTaskSettings(prime *lymcwd.Location, slug string, desktop boardengine.SettingValue) boardengine.BeamMode {
	chain, err := TaskSettingChain(prime, slug)
	if err != nil {
		logger.Warn("hubgeom: the beam settings did not read, the board files show them as not read", "beam", slug, "error", err)
		unread := boardengine.SettingValue{Unread: true}
		return boardengine.BeamMode{Autonomy: unread, PullRequest: unread, WindowPlacement: unread, Account: unread, TaskAccount: unread}
	}
	return readBeamSettings(chain, desktop)
}

// readBeamMode reads the beam slug's settings, its per-task ones up its project chain.
// It also reads the parent branch its origin record names and the pull request its landing record names.
// A read that fails costs only the values it feeds, with a warning.
// A beam whose worktree is not on this machine is errBeamWorktreeAbsent.
// The settings such a beam's runs read are not here to read.
// The one other error is a worktree that cannot be looked up.
func readBeamMode(prime *lymcwd.Location, slug string, desktop boardengine.SettingValue) (boardengine.BeamMode, error) {
	if _, err := os.Stat(fabricengine.WorktreePath(prime, slug)); errors.Is(err, fs.ErrNotExist) {
		return boardengine.BeamMode{}, errBeamWorktreeAbsent
	} else if err != nil {
		return boardengine.BeamMode{}, fmt.Errorf("hubgeom: stat the worktree of the beam %q: %w", slug, err)
	}
	mode := readTaskSettings(prime, slug, desktop)
	origin, found, err := fabricengine.ReadOriginFor(prime, slug)
	if err != nil {
		logger.Warn("hubgeom: the beam's origin record did not read, the board files show no parent branch", "beam", slug, "error", err)
	} else if found {
		mode.ParentBranch = origin.ParentBranch
	}
	beam, err := lymcwd.NamedWorktree(prime.HubPath, slug)
	if err != nil {
		logger.Warn("hubgeom: the beam's worktree did not resolve, the board files show what it holds as not read", "beam", slug, "error", err)
		mode.MaxRuns = boardengine.SettingValue{Unread: true}
		return mode, nil
	}
	mode.MaxRuns = readMaxRuns(beam, slug)
	record, found, err := pawlengine.ReadLanding(loomengine.BeamLandingPath(beam), loomengine.BeamLandingLockPath(beam), slug)
	if err != nil {
		logger.Warn("hubgeom: the beam's landing record did not read, the board files show no pull request", "beam", slug, "error", err)
	} else if found && record.PullRequest != nil {
		mode.PullRequestNumber = record.PullRequest.Number
		mode.PullRequestURL = record.PullRequest.URL
	}
	return mode, nil
}

// readBeamSettings reads each beam setting over chain.
// They are beam.autonomy, beam.pull_request, beam.window_placement, beam.account and beam.task_account.
// beam.account is the orch's account, and beam.task_account the account of the tasks directly below.
// Each value carries the place that set it.
// Autonomy reads as off, on or full.
// A window placement of "" hands the decision to this machine's desktop placement, which desktop holds.
func readBeamSettings(chain dobbyengine.TaskSettingChain, desktop boardengine.SettingValue) boardengine.BeamMode {
	autonomy := readBeamSetting(chain, dobbyengine.AutonomyKey)
	if !autonomy.Unread {
		autonomy.Value = autonomyTexts[dobbyengine.AutonomyLevel(autonomy.Value)]
	}
	window := readBeamSetting(chain, dobbyengine.WindowPlacementKey)
	if !window.Unread && window.Value == "" {
		window = desktop
	}
	return boardengine.BeamMode{
		Autonomy:        autonomy,
		PullRequest:     readBeamSetting(chain, dobbyengine.PullRequestKey),
		WindowPlacement: window,
		Account:         readBeamSetting(chain, dobbyengine.AccountKey),
		TaskAccount:     readBeamSetting(chain, dobbyengine.TaskAccountKey),
	}
}

// readEntryAccounts reads the account each open task and note of the board at boardDir uses, by slug.
// A board that does not read gives none.
// An entry whose account does not resolve is marked unread, with a warning.
func readEntryAccounts(prime *lymcwd.Location, boardDir string) map[string]boardengine.ListedAccount {
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		logger.Warn("hubgeom: the board did not read, the board files show each entry's own account", "error", err)
		return nil
	}
	var entries []ListedEntry
	for _, task := range tasks {
		if task.Kind != boardengine.KindProject && !boardengine.IsDoneStatus(task.Status) {
			entries = append(entries, ListedEntry{Slug: task.Slug, Kind: task.Kind})
		}
	}
	accounts, failures := ListedAccounts(prime, tasks, entries)
	if failures != nil {
		logger.Warn("hubgeom: some accounts did not read, the board files show them as not read", "error", failures)
	}
	return accounts
}

// readBeamSetting reads the per-task key over chain.
// The value's SetBy is the slug of the place that set it, and the root's subject stands for the prime.
// SetBy is empty when the template decides.
// A failed read is marked unread with a warning.
// A beam.account read may reach a beam whose worktree is not on this machine.
// It is marked unread with an info line, since a hub that spans machines expects it.
func readBeamSetting(chain dobbyengine.TaskSettingChain, key string) boardengine.SettingValue {
	value, source, err := dobbyengine.LookupWithSource(chain, key)
	if beam, absent := dobbyengine.IsAccountBeamAbsent(err); absent {
		logger.Info("hubgeom: the account reaches a beam not on this machine, the board files show it as not read", "beam", beam)
		return boardengine.SettingValue{Unread: true}
	}
	if err != nil {
		logger.Warn("hubgeom: a beam setting did not read, the board files show it as not read", "key", configengine.KeyName(dobbyengine.ConfigSpec().Name, key), "error", err)
		return boardengine.SettingValue{Unread: true}
	}
	setting := boardengine.SettingValue{Value: value}
	if source != dobbyengine.TemplateSource {
		setting.SetBy = chain.Places[source].Name
		if setting.SetBy == "" {
			setting.SetBy = boardengine.RootSubject
		}
	}
	return setting
}

// readMaxRuns reads beam.max_runs through the config stack of worktree, whose board subject is own.
// SetBy is own when the worktree's own files set the key, and empty when the hub's default file or the template decides.
// A failed read is marked unread with a warning.
func readMaxRuns(worktree *lymcwd.Location, own string) boardengine.SettingValue {
	cfg, err := dobbyengine.LoadConfig(fabricengine.ConfigDirs(worktree))
	if err != nil {
		logger.Warn("hubgeom: "+configengine.KeyName(dobbyengine.ConfigSpec().Name, dobbyengine.MaxRunsKey)+" did not read, the board files show it as not read", "worktree", own, "error", err)
		return boardengine.SettingValue{Unread: true}
	}
	setting := boardengine.SettingValue{Value: strconv.Itoa(cfg.MaxRuns)}
	ownDirs := configengine.Dirs{Anchor: worktree.AnchorPath()}
	_, _, set, err := configengine.TopLevelValue(ownDirs, dobbyengine.ConfigSpec(), dobbyengine.MaxRunsKey)
	if err != nil {
		logger.Warn("hubgeom: the source of "+configengine.KeyName(dobbyengine.ConfigSpec().Name, dobbyengine.MaxRunsKey)+" did not read, the board files show it as not read", "worktree", own, "error", err)
		return boardengine.SettingValue{Unread: true}
	}
	if set {
		setting.SetBy = own
	}
	return setting
}

// readDesktopPlacement reads this machine's desktop.window_placement through the prime's stack dirs.
// It is set by MachineSubject, and a failed read is marked unread with a warning.
func readDesktopPlacement(dirs configengine.Dirs) boardengine.SettingValue {
	cfg, err := desktophook.LoadConfig(dirs)
	if err != nil {
		logger.Warn("hubgeom: "+configengine.KeyName(desktophook.ConfigSpec().Name, desktophook.WindowPlacementKey)+" did not read, the board files show it as not read", "error", err)
		return boardengine.SettingValue{Unread: true}
	}
	return boardengine.SettingValue{Value: cfg.WindowPlacement, SetBy: boardengine.MachineSubject}
}

// readHubSettings reads the gate slots, the farm, beam.hub_max_runs, the intake's two keys and the default run profiles.
// It reads them through the prime's stack dirs.
// Each that does not read is marked unread with a warning.
func readHubSettings(dirs configengine.Dirs) boardengine.HubSettings {
	var hub boardengine.HubSettings
	if cfg, err := gateslot.LoadConfig(dirs); err != nil {
		logger.Warn("hubgeom: the gate config did not read, the board files show its gate slots and farm as not read", "error", err)
		hub.GateSlots.Unread = true
		hub.Farm.Unread = true
	} else {
		hub.GateSlots.Value = strconv.Itoa(cfg.Slots)
		hub.Farm.Value = farmText(cfg.Farm)
	}
	if cfg, err := dobbyengine.LoadConfig(dirs); err != nil {
		logger.Warn("hubgeom: the prime's beam.yaml did not read, the board files show its hub max runs and intake as not read", "error", err)
		unread := boardengine.SettingValue{Unread: true}
		hub.MaxRuns, hub.IntakeIntervalMin, hub.TriageWaitH = unread, unread, unread
	} else {
		hub.MaxRuns.Value = strconv.Itoa(cfg.HubMaxRuns)
		hub.IntakeIntervalMin.Value = strconv.Itoa(cfg.IntakeIntervalMin)
		hub.TriageWaitH.Value = strconv.Itoa(cfg.TriageWaitH)
	}
	if profiles, err := runprofile.Load(dirs); err != nil {
		logger.Warn("hubgeom: the default run profiles did not read, the board files show them as not read", "error", err)
		hub.DefaultProfilesUnread = true
	} else {
		hub.DefaultProfiles = profiles.Defaults
	}
	return hub
}

// farmText is the board files' text of the hub's farm setting: off, or on with this machine's listener.
func farmText(farm gateslot.FarmConfig) string {
	switch {
	case !farm.Enabled:
		return "off"
	case farm.Listen == "":
		return "on, no listener paired on this machine"
	}
	return "on, listening at " + farm.Listen
}

// ReadAccountOverview reads the accounts an engine keeps for the hub of prime on this machine, through the prime's dirs:
// every registered account with its letters, number, windows and forecasts, and the account a new auto worktree takes.
// kept is false when no engine keeps accounts.
func ReadAccountOverview(prime *lymcwd.Location) (overview shuttleengine.AccountOverview, kept bool, err error) {
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(prime), EngineWorktree(prime))
	if !ok {
		return shuttleengine.AccountOverview{}, false, nil
	}
	overview, err = keeper.AccountOverview()
	return overview, true, err
}

// readAccounts reads the accounts an engine keeps for the hub on this machine, through the prime's dirs.
// It reads none when no engine keeps accounts, and accounts that do not read are marked unread with a warning.
func readAccounts(prime *lymcwd.Location) boardengine.HubAccounts {
	overview, kept, err := ReadAccountOverview(prime)
	if !kept {
		return boardengine.HubAccounts{}
	}
	if err != nil {
		logger.Warn("hubgeom: the accounts did not read, the board files show them as not read", "error", err)
		return boardengine.HubAccounts{Unread: true}
	}
	accounts := boardengine.HubAccounts{Next: overview.Next, NextReason: overview.NextReason, Warnings: overview.Warnings}
	for _, account := range overview.Accounts {
		shown := boardengine.HubAccount{Name: account.Name, BlockedUntil: account.BlockedUntil}
		for _, window := range account.Windows {
			shown.Windows = append(shown.Windows, boardengine.HubAccountWindow(window))
		}
		accounts.Accounts = append(accounts.Accounts, shown)
	}
	return accounts
}

// readMachineName returns this machine's name, or "" with a warning when it does not read.
func readMachineName() string {
	name, err := machinename.Name()
	if err != nil {
		logger.Warn("hubgeom: this machine's name did not read, the board files name no machine", "error", err)
		return ""
	}
	return name
}
