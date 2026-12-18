// runsettings.go — validation of a task payload's run_settings, profile and account before the store write.

package boardcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strconv"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
)

// entrySettingsChecks is what the check of an entry's run_settings, profile and account reads beyond the board.
type entrySettingsChecks struct {
	// profiles loads the hub's run profiles.
	profiles func() (runprofile.Profiles, error)
	// accountValue refuses an account value the hub does not list, naming the way forward.
	// With requireRegistered set it also refuses a value whose account this machine does not register.
	accountValue func(value string, requireRegistered bool) error
}

// prepareEntrySettings validates the run_settings, profile and account of one task payload before the store write.
// It replaces run_settings with its validated form and account with its text, so the board stores those.
// A payload with none of the three fields passes untouched.
// run_settings must be an object of module name to keys, and profile must be a string;
// a non-empty profile must name a run profile that checks.profiles returns.
// account is text or a whole number, in one of the forms boardengine.CheckAccount takes.
// A changed account written as a letter that the hub's letter list lacks is refused.
// So is one whose account this machine does not register, when this machine owns the entry;
// a write from another machine leaves that check to the owner machine.
// A session that may not change the stored values is refused, and the check reads outside the board's write lock:
// it guards a mistaken write, not a determined one.
// It returns a notice when a run is past Seed-Child by the entry's stored status and run_settings or profile change.
// It returns one too when a run holds the entry and its account changes.
func prepareEntrySettings(b *boardengine.Board, fields map[string]any, strandName string, checks entrySettingsChecks) (string, error) {
	settingsValue, settingsPresent := fields["run_settings"]
	profileValue, profilePresent := fields["profile"]
	accountValue, accountPresent := fields["account"]
	if !settingsPresent && !profilePresent && !accountPresent {
		return "", nil
	}
	var validated map[string]any
	if settingsPresent {
		var err error
		if validated, err = validateRunSettings(settingsValue); err != nil {
			return "", err
		}
		fields["run_settings"] = validated
	}
	profile, isString := profileValue.(string)
	if profilePresent && !isString {
		return "", fmt.Errorf("profile must be a string naming a run profile, got %T", profileValue)
	}
	var chosen runprofile.Profile
	if profile != "" {
		profiles, err := checks.profiles()
		if err != nil {
			return "", err
		}
		if chosen, err = profiles.Lookup(profile); err != nil {
			return "", err
		}
	}
	var account string
	if accountPresent {
		var err error
		if account, err = accountText(accountValue); err != nil {
			return "", err
		}
		fields["account"] = account
	}

	slug, _ := fields["slug"].(string)
	stored, found, err := b.GetTask(slug)
	if err != nil {
		return "", err
	}
	if !found {
		stored = boardengine.Task{}
	}
	runSettingsChanged := false
	if settingsPresent {
		same, err := sameRunSettings(stored.RunSettings, validated)
		if err != nil {
			return "", err
		}
		runSettingsChanged = !same
	}
	settingsChanged := runSettingsChanged || (profilePresent && profile != stored.Profile)
	accountChanged := accountPresent && account != stored.Account
	if !settingsChanged && !accountChanged {
		return "", nil
	}
	var profileAlone *profileWrite
	if !runSettingsChanged && !accountChanged {
		profileAlone = &profileWrite{name: profile, profile: chosen}
	}
	if err := refuseRunSettingsCaller(b, strandName, fields, stored, profileAlone); err != nil {
		return "", err
	}
	if accountChanged {
		if err := checkAccountValue(b, fields, stored, account, checks.accountValue); err != nil {
			return "", err
		}
	}
	producer, running := boardengine.RunStatusProducer(stored.Status)
	var settingsNotice, accountNotice string
	if settingsChanged && running && producer != battenrecipe.NameWorktreeCreate && producer != battenrecipe.NameSeedChild {
		settingsNotice = fmt.Sprintf("the run_settings or profile change of %q applies to the next run's Seed-Child; the running pair takes it through `lym config <module> --layer local --set` in the pair", slug)
	}
	if accountChanged && running {
		accountNotice = fmt.Sprintf("the account change of %q reaches the running pair at its next Claude launch, and a session already running keeps its account; a pair pinned with `lym claude account set <letter>` keeps its pin until `lym claude account set auto` is run in the pair", slug)
	}
	return joinNotices(settingsNotice, accountNotice), nil
}

// accountText returns a payload's account value as the board stores it, as text:
// a JSON number becomes its decimal.
// A value that is neither text nor a whole number, or a text in no form boardengine.CheckAccount takes, is refused.
func accountText(value any) (string, error) {
	var text string
	switch typed := value.(type) {
	case string:
		text = typed
	case float64:
		if typed != math.Trunc(typed) || math.Abs(typed) >= 1<<53 {
			return "", fmt.Errorf("account %v is no account number; way forward: give %s", typed, beamsetting.AccountFormsText)
		}
		text = strconv.FormatInt(int64(typed), 10)
	default:
		return "", fmt.Errorf("account must be text or a number, got %T; way forward: give %s", value, beamsetting.AccountFormsText)
	}
	return text, boardengine.CheckAccount(text)
}

// checkAccountValue refuses an account written as a letter that the hub's letter list lacks.
// It also refuses one whose account this machine does not register, but only when this machine owns the entry.
// The entry's owner is its stored one, or for a new entry the owner of the project the payload names, else the prime's.
// The empty clear passes.
func checkAccountValue(b *boardengine.Board, fields map[string]any, stored boardengine.Task, account string, accountValue func(value string, requireRegistered bool) error) error {
	if account == "" {
		return nil
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		return fmt.Errorf("read this machine's identity to judge the entry's owner: %w", err)
	}
	slug, _ := fields["slug"].(string)
	project := stored.Project
	if value, present := fields["project"]; present {
		project, _ = value.(string)
	}
	elsewhere, err := b.EntryOwnedElsewhere(slug, project, here)
	if err != nil {
		return err
	}
	return accountValue(account, !elsewhere)
}

// refuseRunSettingsCaller refuses a run_settings, profile or account change on one entry from a session that may not.
// A session whose strand name carries no slug, the operator's or the hub orch's, may.
// A beam's orch, whose strand name carries the beam's slug and the orch role, may make the change.
// It may do so only when the entry belongs to that beam both as stored and under the project the payload names;
// when the payload names none, the stored project counts.
// The beam's orch may set the profile of the tasks it files under its beam, but it moves no change past the beam's edge.
// Its refusal names the orch of the beam's parent as the way forward, since that orch decides where the work goes.
// A triage-role session may too, since the board's triage guard judges its profile and refuses other changes.
// A run session may change the profile alone on a hub its own hub owns as a sandbox.
// The profile it names must have no block that sets beam.autonomy.
// Every other session whose strand name carries a slug is refused.
// stored is the zero entry when the board does not yet hold the entry.
// profileAlone is the payload's profile when the profile is the one value that changes, nil otherwise.
func refuseRunSettingsCaller(b *boardengine.Board, strandName string, fields map[string]any, stored boardengine.Task, profileAlone *profileWrite) error {
	name, err := agentname.Parse(strandName)
	if err != nil || name.Slug == "" {
		return nil
	}
	// The board's triage guard judges the profile a triage strand's create write names, and refuses the rest.
	if _, isTriage := triageStrandSlug(strandName); isTriage {
		return nil
	}
	refusal := fmt.Errorf("a run_settings, profile or account change is refused from the session %s, which is no orch of the entry's beam; way forward: the operator, the hub orch or the orch of the entry's beam makes the change", strandName)
	if !agentname.MatchesRole(name.Role, agentname.RoleOrch) {
		if profileAlone == nil {
			return refusal
		}
		return refuseSandboxProfile(b, strandName, *profileAlone, refusal)
	}
	project := stored.Project
	if value, present := fields["project"]; present {
		project, _ = value.(string)
	}
	links := []string{project}
	if stored.Slug != "" && stored.Project != project {
		links = append(links, stored.Project)
	}
	for _, link := range links {
		beam, err := b.BeamUnder(link)
		if err != nil {
			return err
		}
		if beam != name.Slug {
			return refuseBeamOrchOutsideBeam(b, strandName, name)
		}
	}
	return nil
}

// profileWrite is a change of an entry's profile alone: the profile's name, and its blocks, nil for the empty clear.
type profileWrite struct {
	name    string
	profile runprofile.Profile
}

// refuseSandboxProfile judges a run session's change of an entry's profile alone.
// It returns nil when the session may make it.
// It may on a hub its own hub owns as a sandbox, as the board reports, the empty clear included.
// A profile with a block that sets beam.autonomy stays refused there.
// That key decides which of the run's steps go to the operator.
// On any other hub it returns refusal, and a sandbox check that fails returns an error naming its cause.
func refuseSandboxProfile(b *boardengine.Board, strandName string, change profileWrite, refusal error) error {
	permitted, err := b.SandboxOwnerRun()
	if err != nil {
		return fmt.Errorf("a profile change is refused from the session %s: whether the session's hub owns this hub as a sandbox cannot be settled: %w; "+
			"way forward: resolve the cause above, or the operator, the hub orch or the orch of the entry's beam makes the change", strandName, err)
	}
	if !permitted {
		return refusal
	}
	recipe, sets := autonomyBlock(change.profile)
	if !sets {
		return nil
	}
	key := configengine.KeyName(beamsetting.Module, beamsetting.AutonomyKey)
	return fmt.Errorf("the profile %q is refused from the session %s: its %s block sets %s, which a run session never sets; "+
		"way forward: name a profile that sets no %s, or the operator or this hub's orch sets the profile",
		change.name, strandName, recipe, key, key)
}

// autonomyBlock returns the first recipe, in sorted order, whose block in profile sets beam.autonomy.
// It also reports whether one does.
func autonomyBlock(profile runprofile.Profile) (string, bool) {
	for _, recipe := range slices.Sorted(maps.Keys(profile)) {
		keys, _ := profile[recipe][beamsetting.Module].(map[string]any)
		if _, sets := keys[beamsetting.AutonomyKey]; sets {
			return recipe, true
		}
	}
	return "", false
}

// refuseBeamOrchOutsideBeam returns the refusal of a change a beam's orch makes outside its own beam.
// A beam's orch writes the board only under its beam,
// so the way forward is a wish, what to make and why, sent through creel to the orch of the beam's parent.
// That orch places the work, the prime's orch when the beam's parent is the prime.
func refuseBeamOrchOutsideBeam(b *boardengine.Board, strandName string, name agentname.Name) error {
	parentBeam, err := b.ParentBeamOf(name.Slug)
	if err != nil {
		return err
	}
	parentOrch := agentname.Name{Shortname: name.Shortname, Slug: parentBeam, Role: agentname.RoleOrch}.String()
	return fmt.Errorf("a run_settings, profile or account change is refused from the session %s: a beam's orch writes only under its own beam %q; "+
		"way forward: pass the wish, what to make and why, to the beam's parent orch with `lym creel post %s --expect-reply \"<wish>\"`, and it decides where the work goes",
		strandName, name.Slug, parentOrch)
}

// validateRunSettings returns a payload's run_settings value validated, as module name to keys.
func validateRunSettings(value any) (map[string]any, error) {
	requested, isObject := value.(map[string]any)
	if value != nil && !isObject {
		return nil, fmt.Errorf("run_settings must be an object of module name to keys, got %T", value)
	}
	documents, err := configreg.PrepareRunSettings(requested)
	if err != nil {
		return nil, err
	}
	validated := make(map[string]any, len(documents))
	for module, document := range documents {
		var keys map[string]any
		if err := yaml.Unmarshal(document, &keys); err != nil {
			return nil, fmt.Errorf("run_settings for module %q: decode validated keys: %w", module, err)
		}
		validated[module] = keys
	}
	return validated, nil
}

// sameRunSettings reports whether two run settings values are equal as the board stores them;
// an empty value equals an absent one.
func sameRunSettings(stored, requested map[string]any) (bool, error) {
	storedJSON, err := json.Marshal(stored)
	if err != nil {
		return false, err
	}
	requestedJSON, err := json.Marshal(requested)
	if err != nil {
		return false, err
	}
	if len(stored) == 0 && len(requested) == 0 {
		return true, nil
	}
	return bytes.Equal(storedJSON, requestedJSON), nil
}

// strandNameFromEnv returns the calling session's strand name.
func strandNameFromEnv() string {
	return os.Getenv(agentname.StrandNameEnv)
}

// sessionOf returns the calling session's strand name,
// and the check of whether that session is a run of another hub that owns the hub of location as a sandbox.
// The check reads the machine's hubs only when a write calls it, and it is nil for a nil location.
func sessionOf(location *lymcwd.Location) (string, func() (bool, error)) {
	strandName := strandNameFromEnv()
	if location == nil {
		return strandName, nil
	}
	return strandName, func() (bool, error) { return sandboxhub.RunMayWrite(strandName, location.HubPath) }
}
