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
	"slices"
	"strconv"

	"github.com/Knatte18/loomyard/internal/beamsetting"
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
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// errBeamWorktreeAbsent marks a beam whose worktree is not on this machine, which a hub that spans machines expects.
var errBeamWorktreeAbsent = errors.New("the beam's worktree is not on this machine")

// BoardSettingKeys returns the config keys whose values the board's settings show, by module.
// Each names a top-level key of its module's file, so a write to it or below it changes what the board shows.
func BoardSettingKeys() map[string][]string {
	return map[string][]string{
		dobbyengine.ConfigSpec().Name: {
			dobbyengine.AutonomyKey, dobbyengine.PullRequestKey, dobbyengine.WindowPlacementKey, dobbyengine.MaxRunsKey,
			dobbyengine.HubMaxRunsKey, dobbyengine.AccountKey, dobbyengine.TaskAccountKey, dobbyengine.GateHostKey,
			dobbyengine.IntakeIntervalMinKey, dobbyengine.TriageWaitHKey, beamsetting.TriageCadenceKey, beamsetting.TriageTypesKey,
			beamsetting.AutonomyCellsKey,
		},
		desktophook.ConfigSpec().Name: {desktophook.WindowPlacementKey},
		gateslot.ConfigSpec().Name:    {gateslot.SlotsKey, gateslot.FarmKey},
		boardengine.ConfigSpec().Name: {boardengine.DefaultRecipeKey},
		runprofile.ModuleName:         {runprofile.DefaultsEntry},
	}
}

// BeamModes reads the settings of the root and of each beam named, for the hub whose board directory is boardDir.
// It also reads the settings the hub holds once and this machine's name.
// It reads the account each open task runs on too.
// A board that does not read leaves them out.
// Each per-task setting is read as the runs read it.
// beam.max_runs is read through the worktree's own config stack, and the hub's settings through the prime's.
// A beam is left out only when its worktree is absent on this machine or, with a warning, cannot be looked up.
// A setting that does not read is marked unread with a warning, so it costs only its own cell.
// The one wider cost is beam.max_runs, read by loading the worktree's whole beam.yaml:
// a value that load refuses marks it unread too.
// A parent branch or pull request whose record does not read stays empty, with a warning.
func BeamModes(boardDir string, beams []string) (boardengine.BeamModes, error) {
	prime, err := primeOfBoard(boardDir)
	if err != nil {
		return boardengine.BeamModes{}, err
	}
	primeDirs := fabricengine.ConfigDirs(prime)
	desktop := readDesktopPlacement(primeDirs)
	rootCells, _ := AutonomyWithRefusal(prime, prime.WorktreeName)
	modes := boardengine.BeamModes{
		Machine:   readMachineName(),
		Root:      readRootMode(prime, desktop),
		Beams:     make(map[string]boardengine.BeamMode, len(beams)),
		Hub:       readHubSettings(prime, primeDirs),
		RootCells: rootCells,
		TableKeys: AutonomyTableKeys(),
	}
	modes.Accounts = readEntryAccounts(prime, boardDir)
	modes.Hub.Logins, modes.Hub.LoginsUnread = readAccountLogins(prime)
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
		return boardengine.BeamMode{
			Autonomy: unread, TriageCadence: unread, TriageTypes: unread, PullRequest: unread, WindowPlacement: unread,
			Account: unread, TaskAccount: unread,
		}
	}
	return readBeamSettings(chain, desktop)
}

// readBeamMode reads the beam slug's settings, its per-task ones up its project chain.
// It also reads the parent branch its origin record names and the pull request its landing record names.
// A read that fails costs only the values it feeds, with a warning.
// A beam whose worktree is not on this machine is errBeamWorktreeAbsent.
// The settings such a beam's runs read are not here to read.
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
// beam.account is the orch's account, and beam.task_account the account of the tasks directly below.
// Each value carries the place that set it.
// Autonomy reads as off or on.
// A window placement of "" hands the decision to this machine's desktop placement, which desktop holds.
// A beam marked for an end pull request shows how its own landing goes.
func readBeamSettings(chain dobbyengine.TaskSettingChain, desktop boardengine.SettingValue) boardengine.BeamMode {
	window := readBeamSetting(chain, dobbyengine.WindowPlacementKey)
	if !window.Unread && window.Value == "" {
		window = desktop
	}
	return boardengine.BeamMode{
		Autonomy:        readBeamSetting(chain, dobbyengine.AutonomyKey),
		TriageCadence:   readBeamSetting(chain, beamsetting.TriageCadenceKey),
		TriageTypes:     readBeamSetting(chain, beamsetting.TriageTypesKey),
		PullRequest:     readPullRequestSetting(chain),
		WindowPlacement: window,
		Account:         readBeamSetting(chain, dobbyengine.AccountKey),
		TaskAccount:     readBeamSetting(chain, dobbyengine.TaskAccountKey),
	}
}

// readPullRequestSetting reads beam.pull_request over chain.
// For a head marked for an end pull request the value is how that head lands, set by the head itself.
// A failed read is marked unread with a warning.
func readPullRequestSetting(chain dobbyengine.TaskSettingChain) boardengine.SettingValue {
	head := chain.Places[0]
	if !head.EndPullRequest {
		return readBeamSetting(chain, dobbyengine.PullRequestKey)
	}
	value, err := dobbyengine.LookupPullRequest(chain)
	if err != nil {
		logger.Warn("hubgeom: a beam setting did not read, the board files show it as not read", "key", configengine.KeyName(dobbyengine.ConfigSpec().Name, dobbyengine.PullRequestKey), "error", err)
		return boardengine.SettingValue{Unread: true}
	}
	return boardengine.SettingValue{Value: value, SetBy: head.Name}
}

// readEntryAccounts reads the account each open task of the board at boardDir runs on, by slug.
// A board that does not read gives none.
// A task whose account does not read is marked unread, with a warning.
func readEntryAccounts(prime *lymcwd.Location, boardDir string) map[string]boardengine.ListedAccount {
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		logger.Warn("hubgeom: the board did not read, the board files show no task's account", "error", err)
		return nil
	}
	var slugs []string
	for _, task := range tasks {
		if task.Kind == boardengine.KindTask && !boardengine.IsDoneStatus(task.Status) {
			slugs = append(slugs, task.Slug)
		}
	}
	accounts, failures := ListedAccounts(prime, slugs)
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
// SetBy is own when the worktree's own files set the key, the Bolt checkout's file among them for the prime.
// It is empty when the Bolt checkout's file decides for a beam, or the template decides.
// A failed read is marked unread with a warning.
func readMaxRuns(worktree *lymcwd.Location, own string) boardengine.SettingValue {
	cfg, err := dobbyengine.LoadConfig(fabricengine.ConfigDirs(worktree))
	if err != nil {
		logger.Warn("hubgeom: "+configengine.KeyName(dobbyengine.ConfigSpec().Name, dobbyengine.MaxRunsKey)+" did not read, the board files show it as not read", "worktree", own, "error", err)
		return boardengine.SettingValue{Unread: true}
	}
	setting := boardengine.SettingValue{Value: strconv.Itoa(cfg.MaxRuns)}
	_, _, set, err := configengine.TopLevelValue(OwnSettingDirs(worktree), dobbyengine.ConfigSpec(), dobbyengine.MaxRunsKey)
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
// It reads them through dirs, the prime's stack dirs, and the farm's beam.gate_host up the prime's chain.
// Each that does not read is marked unread with a warning.
func readHubSettings(prime *lymcwd.Location, dirs configengine.Dirs) boardengine.HubSettings {
	var hub boardengine.HubSettings
	if cfg, err := gateslot.LoadConfig(dirs); err != nil {
		logger.Warn("hubgeom: the gate config did not read, the board files show its gate slots and farm as not read", "error", err)
		hub.GateSlots.Unread = true
		hub.Farm.Unread = true
	} else {
		hub.GateSlots.Value = strconv.Itoa(cfg.Slots)
		hub.Farm = readFarmSetting(prime, dirs, cfg.Farm)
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

// farmOffText is the board files' farm value while gate.farm.enabled is false.
const farmOffText = "off"

// readFarmSetting reads where the hub's tier runs go, as the board files show it, with the place that set it.
// It is off, set where gate.farm.enabled is set, while the farm is disabled.
// Otherwise it is the root's beam.gate_host, read up the prime's chain.
// It leaves out this machine's listener address, since the board files are pushed to a remote that may be public.
// A read that fails is marked unread with a warning.
func readFarmSetting(prime *lymcwd.Location, dirs configengine.Dirs, farm gateslot.FarmConfig) boardengine.SettingValue {
	if farm.Enabled {
		return readBeamSetting(primeOnlyChain(prime), dobbyengine.GateHostKey)
	}
	setBy, err := farmEnabledSetBy(dirs)
	if err != nil {
		logger.Warn("hubgeom: the source of "+configengine.KeyName(gateslot.ConfigSpec().Name, gateslot.FarmEnabledKey)+" did not read, the board files show the farm as not read", "error", err)
		return boardengine.SettingValue{Unread: true}
	}
	return boardengine.SettingValue{Value: farmOffText, SetBy: setBy}
}

// farmEnabledSetBy returns the board subject of the highest file layer under dirs that sets gate.farm.enabled.
// The machine layer is this machine's config, and every other file layer is the prime's own.
// It is empty when no file sets the key, so the template decides.
func farmEnabledSetBy(dirs configengine.Dirs) (string, error) {
	spec := gateslot.ConfigSpec()
	layers, err := configengine.Layers(dirs, spec)
	if err != nil {
		return "", err
	}
	for i := len(layers) - 1; i >= 0; i-- {
		units, err := yamlengine.LeafPaths(layers[i].Bytes, spec.OpenMaps, spec.WholeEntries)
		if err != nil {
			return "", err
		}
		if !slices.Contains(units, gateslot.FarmEnabledKey) {
			continue
		}
		if layers[i].Layer == configengine.LayerMachine {
			return boardengine.MachineSubject, nil
		}
		return boardengine.RootSubject, nil
	}
	return "", nil
}

// ReadAccountOverview reads the accounts an engine keeps for the hub of prime on this machine:
// each of the hub's registered accounts with its letters, number, windows and forecasts,
// and the account a fresh auto session takes.
// kept is false when no engine keeps accounts.
func ReadAccountOverview(prime *lymcwd.Location) (overview shuttleengine.AccountOverview, kept bool, err error) {
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(prime), EngineWorktree(prime))
	if !ok {
		return shuttleengine.AccountOverview{}, false, nil
	}
	overview, err = keeper.AccountOverview()
	return overview, true, err
}

// readAccountLogins reads when the login of each of the hub's accounts on this machine runs out.
// With no engine keeping accounts it reads none.
// Accounts that do not read are marked unread, with a warning.
func readAccountLogins(prime *lymcwd.Location) ([]boardengine.AccountLogin, bool) {
	overview, kept, err := ReadAccountOverview(prime)
	if err != nil {
		logger.Warn("hubgeom: the hub's accounts did not read, the board files show their logins as not read", "error", err)
		return nil, true
	}
	if !kept {
		return nil, false
	}
	var logins []boardengine.AccountLogin
	for _, account := range overview.Accounts {
		logins = append(logins, boardengine.AccountLogin{Name: account.Name, EndsAt: account.LoginEndsAt})
	}
	return logins, false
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
