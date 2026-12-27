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
	// accountValue checks that an account value is one the hub lists.
	// With requireRegistered set it also checks that this machine registers the account.
	accountValue func(value string, requireRegistered bool) error
}

// prepareEntrySettings validates the run_settings, profile and account of one task payload before the store write.
// It replaces run_settings with its validated form and account with its text, so the board stores those.
// A payload with none of the three fields passes untouched.
// run_settings is an object of module name to keys, or null.
// profile is empty or the name of a run profile of the hub, and account is text or a whole number in an account form.
// A changed account letter the hub lacks is refused,
// as is, on an entry this machine owns, one this machine does not register.
// A change of the stored values from a session that may not make it is refused.
// That check reads outside the board's write lock: it guards a mistaken write, not a determined one.
// It returns a notice for a change that a run holding the entry takes up only later.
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
		accountNotice = fmt.Sprintf("the account change of %q reaches the running pair at its next Claude launch, and a session already running keeps its account; a pair pinned with `lym claude account set <letter>` keeps its pin until `lym claude account set auto` is run in the anchored directory of the pair's worktree", slug)
	}
	return joinNotices(settingsNotice, accountNotice), nil
}

// accountText returns a payload's account value as the board stores it, as text.
// A JSON number becomes its decimal.
// The value must be text or a whole number below 2^53 in size, and its text one of the account forms the board accepts.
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

// checkAccountValue checks that an account written as a letter appears in the hub's letter list.
// It also checks that this machine registers the account, but only when this machine owns the entry.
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

// refuseRunSettingsCaller checks that the session of strandName may change an entry's run_settings, profile or account.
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
// With callerReadNothing, a nil error lets the change pass, and a non-nil error is the refusal.
// Any other result names the fact to read before judging again.
//
// A session whose strand name carries no slug, such as the operator's or the hub orch's, may make the change.
// A session whose strand name cannot be parsed may make it too.
// A triage-role session passes this check too.
// A beam's orch, whose strand name carries the beam's slug and the orch role, may make it when every project
// the entry belongs to lies under its beam, and the change then stays within that beam.
// Any other session with a slug may make only a change of the profile alone, on a hub that the session's own hub
// owns as a sandbox, when the new profile sets no autonomy key of the beam module.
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

// autonomyBlock returns the first recipe, in sorted order, whose block in profile sets the beam module's autonomy key.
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
// The check is nil for a nil location.
func sessionOf(location *lymcwd.Location) (string, func() (bool, error)) {
	strandName := strandNameFromEnv()
	if location == nil {
		return strandName, nil
	}
	return strandName, func() (bool, error) { return sandboxhub.RunMayWrite(strandName, location.HubPath) }
}
