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
// It reads from the board only what the judgement of that session asks for, one read after another.
// stored is the zero entry when the board does not yet hold the entry.
// profileAlone is the payload's profile when the profile is the one value that changes, nil otherwise.
func refuseRunSettingsCaller(b *boardengine.Board, strandName string, fields map[string]any, stored boardengine.Task, profileAlone *profileWrite) error {
	project := stored.Project
	if value, present := fields["project"]; present {
		project, _ = value.(string)
	}
	facts := callerFacts{strandName: strandName, links: []string{project}, profileAlone: profileAlone}
	if stored.Slug != "" && stored.Project != project {
		facts.links = append(facts.links, stored.Project)
	}
	for {
		next, refusal := judgeRunSettingsCaller(facts)
		switch next {
		case callerReadNothing:
			return refusal
		case callerReadLinkBeam:
			beam, err := b.BeamUnder(facts.links[len(facts.beams)])
			if err != nil {
				return err
			}
			facts.beams = append(facts.beams, beam)
		case callerReadSandbox:
			facts.sandboxPermitted, facts.sandboxErr = b.SandboxOwnerRun()
			facts.sandboxRead = true
		case callerReadParentBeam:
			name, err := agentname.Parse(strandName)
			if err != nil {
				return err
			}
			if facts.parentBeam, err = b.ParentBeamOf(name.Slug); err != nil {
				return err
			}
			facts.parentRead = true
		}
	}
}

// callerFacts is what has been read about one change of an entry's run_settings, profile or account.
type callerFacts struct {
	// strandName is the calling session's strand name.
	strandName string
	// links are the projects the entry belongs to: the payload's, then the stored one when an existing entry differs.
	links []string
	// beams holds the beam above each of the links read so far, in their order.
	beams []string
	// profileAlone is the payload's profile when the profile is the one value that changes, nil otherwise.
	profileAlone *profileWrite
	// sandboxRead reports that the sandbox check ran, with its answer in sandboxPermitted and sandboxErr.
	sandboxRead      bool
	sandboxPermitted bool
	sandboxErr       error
	// parentRead reports that parentBeam holds the slug of the session's beam's parent.
	parentRead bool
	parentBeam string
}

// callerRead names the fact the judgement of a caller needs next.
type callerRead int

const (
	// callerReadNothing means the judgement is final.
	callerReadNothing callerRead = iota
	// callerReadLinkBeam asks for the beam above the first of the links not yet read.
	callerReadLinkBeam
	// callerReadSandbox asks whether the session's hub owns this hub as a sandbox.
	callerReadSandbox
	// callerReadParentBeam asks for the parent of the session's beam.
	callerReadParentBeam
)

// judgeRunSettingsCaller judges whether a session may change an entry's run_settings, profile or account.
// With callerReadNothing a nil error lets the change pass and an error refuses it;
// any other result names the fact to read before judging again.
//
// A session whose strand name carries no slug, the operator's or the hub orch's, may.
// So may a triage-role session, since the board's triage guard judges its profile and refuses other changes.
// A beam's orch, whose strand name carries the beam's slug and the orch role, may when every link lies under its beam,
// and it moves no change past the beam's edge:
// its refusal names the orch of the beam's parent as the way forward, since that orch decides where the work goes.
// Any other session with a slug is refused, with one exception for a change of the profile alone.
// Such a session may make it on a hub its own hub owns as a sandbox, if the new profile sets no beam.autonomy.
// That key decides which of the run's steps go to the operator.
func judgeRunSettingsCaller(facts callerFacts) (callerRead, error) {
	name, err := agentname.Parse(facts.strandName)
	if err != nil || name.Slug == "" {
		return callerReadNothing, nil
	}
	if _, isTriage := triageStrandSlug(facts.strandName); isTriage {
		return callerReadNothing, nil
	}
	refusal := fmt.Errorf("a run_settings, profile or account change is refused from the session %s, which is no orch of the entry's beam; way forward: the operator, the hub orch or the orch of the entry's beam makes the change", facts.strandName)
	if !agentname.MatchesRole(name.Role, agentname.RoleOrch) {
		if facts.profileAlone == nil {
			return callerReadNothing, refusal
		}
		if !facts.sandboxRead {
			return callerReadSandbox, nil
		}
		if facts.sandboxErr != nil {
			return callerReadNothing, fmt.Errorf("a profile change is refused from the session %s: whether the session's hub owns this hub as a sandbox cannot be settled: %w; "+
				"way forward: resolve the cause above, or the operator, the hub orch or the orch of the entry's beam makes the change", facts.strandName, facts.sandboxErr)
		}
		if !facts.sandboxPermitted {
			return callerReadNothing, refusal
		}
		recipe, sets := autonomyBlock(facts.profileAlone.profile)
		if !sets {
			return callerReadNothing, nil
		}
		key := configengine.KeyName(beamsetting.Module, beamsetting.AutonomyKey)
		return callerReadNothing, fmt.Errorf("the profile %q is refused from the session %s: its %s block sets %s, which a run session never sets; "+
			"way forward: name a profile that sets no %s, or the operator or this hub's orch sets the profile",
			facts.profileAlone.name, facts.strandName, recipe, key, key)
	}
	for i := range facts.links {
		if i >= len(facts.beams) {
			return callerReadLinkBeam, nil
		}
		if facts.beams[i] == name.Slug {
			continue
		}
		if !facts.parentRead {
			return callerReadParentBeam, nil
		}
		parentOrch := agentname.Name{Shortname: name.Shortname, Slug: facts.parentBeam, Role: agentname.RoleOrch}.String()
		return callerReadNothing, fmt.Errorf("a run_settings, profile or account change is refused from the session %s: a beam's orch writes only under its own beam %q; "+
			"way forward: pass the wish, what to make and why, to the beam's parent orch with `lym creel post %s --expect-reply \"<wish>\"`, and it decides where the work goes",
			facts.strandName, name.Slug, parentOrch)
	}
	return callerReadNothing, nil
}

// profileWrite is a change of an entry's profile alone: the profile's name, and its blocks, nil for the empty clear.
type profileWrite struct {
	name    string
	profile runprofile.Profile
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
