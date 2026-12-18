// reinterpret.go carries a hub across the move of beam.pull_request and beam.land_notice onto the per-task lookup.
// It also carries a hub across the renaming of beam.pull_request's on to review and merge to trail.
// It carries a hub across the renaming of beam.autonomy's unattended to full as well.
// It carries a hub across the renaming of beam.autonomy's false and true to halts too,
// and there it matches a YAML or JSON boolean as it matches text.
// The retirement of the level off, which halts replaced, renames off the same way.
// Each rewrites the hub's beam.yaml and flags each beam.yaml in the hub that still holds a retired value.
// The withdrawal of beam.pull_request's merge-in as a settable value flags the worktree files that still set it.
// It also drops the value from the run settings of the board's entries.
// The change of beam.triage_batch_min to a cap flags each beam.yaml in the hub that sets it short of the template's.
// It flags each board entry whose run_settings do so too, and each such block of the hub's run profiles.
// The wait an immediate beam.triage_cadence now puts on an agent's note flags each of those places that sets immediate.
// The move also carries the beam settings the board's entries hold into the live worktrees that need them.
// The renamings of unattended and of the booleans also rewrite the local beam.yaml of a machine's worktrees.
// A renaming also renames the values the board's entries and the hub's run profiles hold in their run settings.
// It renames them in each worktree's own beam.yaml as well, on every reconcile of that worktree.
// That reconcile renames an older build's account values there too.

package dobbyengine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// PerTaskSettingsReinterpretationID names the per-task lookup change.
// That change moved beam.pull_request and beam.land_notice onto the lookup.
const PerTaskSettingsReinterpretationID = "beam-per-task-settings"

// The values the per-task lookup retired, which no layer may hold now.
const (
	retiredPullRequestRequired = "required"
	retiredLandNoticeAll       = "all"
	retiredLandNoticePerTask   = "per-task"
)

// requiredLoss says what the review that replaces a retired required no longer does.
const requiredLoss = "review does not keep what required meant: `lym beam ready` no longer refuses a beam with no pull request" +
	" recorded, and a task missing an origin fact now lands locally instead of halting"

// requiredWayForward says how to make every landing go through a pull request again.
const requiredWayForward = "to require a pull request for every landing, require pull requests with GitHub branch rules" +
	" on the parent branch, which review follows; `lym config beam --set pull_request=trail` in the prime's worktree" +
	" also demands one for every landing that inherits the prime's value, but it opens and squash-merges that pull request on GitHub at once, with no review"

// retiredReplacements maps each key's value the per-task lookup retired to the value that stands in for it.
func retiredReplacements() map[string]map[string]string {
	return map[string]map[string]string{
		PullRequestKey: {retiredPullRequestRequired: PullRequestReview},
		LandNoticeKey:  {retiredLandNoticeAll: LandNoticeOn, retiredLandNoticePerTask: LandNoticeOff},
	}
}

// PullRequestModesReinterpretationID names the change that renamed beam.pull_request's on to review and merge to trail.
const PullRequestModesReinterpretationID = "beam-pull-request-modes"

// The beam.pull_request values the mode names replaced.
const (
	renamedPullRequestOn    = "on"
	renamedPullRequestMerge = "merge"
)

// renamedModes maps each renamed beam.pull_request value to the value that now means the same.
func renamedModes() map[string]map[string]string {
	return map[string]map[string]string{
		PullRequestKey: {renamedPullRequestOn: PullRequestReview, renamedPullRequestMerge: PullRequestTrail},
	}
}

// ReinterpretPullRequestModes carries a hub's beam config across the renamed values of beam.pull_request.
// An on in the hub file becomes review and a merge becomes trail.
// A merge keeps what it meant.
// An on does too, except that its review now ends only on the operator's word whatever the beam.autonomy.
// The own beam.yaml files of each worktree it is told are read too.
// A renamed value in one is flagged, and the reconcile walk of that worktree rewrites it.
// Only a value in a worktree's local file is flagged with the way forward.
// A read that fails is flagged and never fails the reinterpretation.
// A file with no renamed value is returned unchanged.
func ReinterpretPullRequestModes(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	rewritten, rewrote, flagged, err = rewriteHubFile(existing, renamedModes())
	if err != nil {
		return nil, nil, nil, err
	}
	worktreeFlags, _ := flagRetiredValues(worktrees, renamedModes())
	return rewritten, rewrote, append(flagged, worktreeFlags...), nil
}

// PullRequestMergeInReinterpretationID names the change that took merge-in from the values a layer may set.
// The key is beam.pull_request.
const PullRequestMergeInReinterpretationID = "beam-pull-request-merge-in"

// ReinterpretPullRequestMergeIn reports each worktree's own beam.yaml file that still sets beam.pull_request to merge-in.
// No value stands in for merge-in, so nothing is rewritten:
// each such file is flagged with the values the key takes and the command that sets one.
// A merge-in in the hub file is refused by the beam load's check of the per-task values, which covers that file.
// A worktree whose files cannot be read is flagged too and never fails the reinterpretation.
// The hub file's bytes come back unchanged.
func ReinterpretPullRequestMergeIn(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	for _, worktree := range worktrees {
		label := worktreeLabel(worktree)
		value, path, set, err := ownTaskSetting(configengine.Dirs{Anchor: worktree.Anchor}, PullRequestKey)
		if err != nil {
			flagged = append(flagged, fmt.Sprintf("the beam.yaml files of %s could not be read: %v; way forward: fix the file the error names", label, err))
			continue
		}
		if !set || value != PullRequestMergeIn {
			continue
		}
		local := path == configengine.LocalFile(worktree.Anchor, beamsetting.Module)
		flagged = append(flagged, fmt.Sprintf("%s sets %s: %s, which no layer takes now, so beam.yaml stops loading there; way forward: run `%s --set %s=<%s>` in %s",
			path, keyName(PullRequestKey), PullRequestMergeIn, beamSetCommand(local), PullRequestKey, strings.Join(beamsetting.PullRequestValues(), "|"), label))
	}
	return existing, nil, flagged, nil
}

// AutonomyFullReinterpretationID names the change that renamed beam.autonomy's unattended to full.
const AutonomyFullReinterpretationID = "beam-autonomy-full"

// renamedAutonomyUnattended is the beam.autonomy value full replaced.
const renamedAutonomyUnattended = "unattended"

// renamedAutonomyLevels maps the renamed beam.autonomy value to the value that now means the same.
func renamedAutonomyLevels() map[string]map[string]string {
	return map[string]map[string]string{
		AutonomyKey: {renamedAutonomyUnattended: beamsetting.AutonomyFull},
	}
}

// renamedAutonomyBooleans maps each beam.autonomy boolean, as its text, to the level that now stands in for it.
// false once meant the level off, which halts replaced.
func renamedAutonomyBooleans() map[string]map[string]string {
	return map[string]map[string]string{
		AutonomyKey: {"false": beamsetting.AutonomyHalts, "true": beamsetting.AutonomyHalts},
	}
}

// retiredAutonomyOff is the beam.autonomy level halts replaced.
const retiredAutonomyOff = "off"

// renamedAutonomyOff maps the retired beam.autonomy level off to halts, the level that replaced it.
func renamedAutonomyOff() map[string]map[string]string {
	return map[string]map[string]string{
		AutonomyKey: {retiredAutonomyOff: beamsetting.AutonomyHalts},
	}
}

// autonomyOffWidening says what halts does where off stood.
// The three rows that read the operator at off now read the orch.
const autonomyOffWidening = "which hands the orch the start queue's moves, the per-worktree and run_settings keys and the capacity keys " +
	"the operator took at off; the orch still reports each queue move and capacity change"

// ReinterpretAutonomyFull carries a hub's beam config across the renaming of beam.autonomy's unattended to full.
// An unattended in the hub file becomes full, which keeps what it meant.
// The own beam.yaml files of each worktree it is told are read too.
// An unattended in one is flagged, and the reconcile walk of that worktree rewrites it.
// Only a value in a worktree's local file is flagged with the way forward.
// A read that fails is flagged and never fails the reinterpretation.
// A file with no renamed value is returned unchanged.
func ReinterpretAutonomyFull(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	rewritten, rewrote, flagged, err = rewriteHubFile(existing, renamedAutonomyLevels())
	if err != nil {
		return nil, nil, nil, err
	}
	worktreeFlags, _ := flagRetiredValues(worktrees, renamedAutonomyLevels())
	return rewritten, rewrote, append(flagged, worktreeFlags...), nil
}

// AutonomyLevelsReinterpretationID names the change that renamed beam.autonomy's false and true to levels.
const AutonomyLevelsReinterpretationID = "beam-autonomy-levels"

// ReinterpretAutonomyLevels carries a hub's beam config across the renaming of beam.autonomy's levels.
// The renamed levels are false and true, which both become halts, since off, which false once became, is retired.
// A true keeps what it meant, and a false gains the steps halts gives the orch where off left them to the operator.
// A boolean and the text of one are both renamed.
// The own beam.yaml files of each worktree it is told are read too.
// A false or true in one is flagged, and the reconcile walk of that worktree rewrites it.
// Only a value in a worktree's local file is flagged with the way forward.
// A read that fails is flagged and never fails the reinterpretation.
// A file with no renamed value is returned unchanged.
func ReinterpretAutonomyLevels(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	rewritten, rewrote, flagged, err = rewriteHubFile(existing, renamedAutonomyBooleans())
	if err != nil {
		return nil, nil, nil, err
	}
	worktreeFlags, _ := flagRetiredValues(worktrees, renamedAutonomyBooleans())
	return rewritten, rewrote, append(flagged, worktreeFlags...), nil
}

// TriageBatchCapReinterpretationID names the change that made beam.triage_batch_min a cap on a note's total wait.
const TriageBatchCapReinterpretationID = "beam-triage-batch-cap"

// triageBatchCapMeaning says what a set beam.triage_batch_min now does.
const triageBatchCapMeaning = "which now caps a note's total wait, the wait for the driver run that filed it included, " +
	"so a driver run's follow-up notes are sent once it passes, whether or not the run has ended"

// triageBatchCapDefault is the template's beam.triage_batch_min.
const triageBatchCapDefault = 240

// belowTriageBatchCapDefault reports whether a set beam.triage_batch_min is shorter than the template's.
// Raising such a value to the template's lengthens the wait.
// A value that is no whole number counts as shorter.
func belowTriageBatchCapDefault(value any) bool {
	minutes, err := strconv.Atoi(fmt.Sprint(value))
	return err != nil || minutes < triageBatchCapDefault
}

// FlagTriageBatchCap carries a hub's beam config across the change of what beam.triage_batch_min means.
// It was the wait after which a batch listed a note, and it now also bounds a note's wait for its driver run.
// A set value shorter than the template's is flagged with the command that raises it, and every value is kept.
// The hub's beam.yaml is read, and so are the own files of each worktree it is told.
// A read of a worktree's files that fails is flagged and never fails the reinterpretation.
// The hub file's bytes come back unchanged.
func FlagTriageBatchCap(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	return flagSetBeamValues(existing, worktrees, beamsetting.TriageBatchMinKey, belowTriageBatchCapDefault, func(local bool, where string) string {
		return fmt.Sprintf("%s; way forward: to let them wait longer, run `%s --set %s=%d` %s",
			triageBatchCapMeaning, beamSetCommand(local), beamsetting.TriageBatchMinKey, triageBatchCapDefault, where)
	})
}

// flagSetBeamValues flags each value of key that flags answers true for.
// It reads the hub file's bytes and the own files of each told worktree.
// Each line names the file's setting and ends with what after returns.
// after is told whether the value sits in a local file, and where the way forward runs.
// A read of a worktree's files that fails is flagged and never fails the call.
// The hub file's bytes come back unchanged.
func flagSetBeamValues(existing []byte, worktrees []configengine.HubWorktree, key string, flags func(value any) bool, after func(local bool, where string) string) (rewritten []byte, rewrote, flagged []string, err error) {
	var keys map[string]any
	if err := yaml.Unmarshal(existing, &keys); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the beam config: %w", err)
	}
	if value, set := keys[key]; set && flags(value) {
		flagged = append(flagged, fmt.Sprintf("sets %s: %v, %s", keyName(key), value, after(false, "from the prime")))
	}
	for _, worktree := range worktrees {
		label := worktreeLabel(worktree)
		value, path, set, err := ownTaskSetting(configengine.Dirs{Anchor: worktree.Anchor}, key)
		if err != nil {
			flagged = append(flagged, fmt.Sprintf("the beam.yaml files of %s could not be read: %v; way forward: fix the file the error names", label, err))
			continue
		}
		if !set || !flags(value) {
			continue
		}
		local := path == configengine.LocalFile(worktree.Anchor, beamsetting.Module)
		flagged = append(flagged, fmt.Sprintf("%s sets %s: %v, %s", path, keyName(key), value, after(local, "in "+label)))
	}
	return existing, nil, flagged, nil
}

// FlagTriageBatchCapEntries flags the board entries at boardDir that set a short beam.triage_batch_min in run_settings.
// Short is below the template's value.
// It judges the entries a note's triage reads: a note that is not done, and a plain project.
// Each line names the command that raises the value, and nothing is written.
// A board that cannot be read gives one line saying so.
func FlagTriageBatchCapEntries(boardDir string) []string {
	return flagNoteTriageEntries(boardDir, beamsetting.TriageBatchMinKey, belowTriageBatchCapDefault, triageBatchCapDefault,
		func(slug string, value any, payload []byte) string {
			return fmt.Sprintf("the board entry %s sets %s: %v in its run_settings, %s; way forward: to let them wait longer, run `lym board upsert '%s'`",
				slug, keyName(beamsetting.TriageBatchMinKey), value, triageBatchCapMeaning, payload)
		})
}

// flagNoteTriageEntries flags each board entry at boardDir whose run_settings value of key flags answers true for.
// It judges the entries a note's triage reads: a note that is not done, and a plain project.
// Each line is what line returns, given the upsert payload that sets beam.triage_batch_min to batchMin on the entry.
// A board that cannot be read gives one line saying so.
func flagNoteTriageEntries(boardDir, key string, flags func(value any) bool, batchMin int, line func(slug string, value any, payload []byte) string) []string {
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		return []string{fmt.Sprintf("the board's entries could not be read, so no %s in their run_settings is judged: %v; way forward: fix the file the error names",
			keyName(key), err)}
	}
	var flagged []string
	for _, task := range tasks {
		openNote := task.Kind == boardengine.KindNote && !boardengine.IsDoneStatus(task.Status)
		plainProject := task.Kind == boardengine.KindProject && !task.Beam
		if !openNote && !plainProject {
			continue
		}
		beam, _ := task.RunSettings[beamsetting.Module].(map[string]any)
		value, set := beam[key]
		if !set || !flags(value) {
			continue
		}
		// An upsert replaces run_settings whole, so the command carries every other key the entry holds.
		changedBeam := maps.Clone(beam)
		changedBeam[beamsetting.TriageBatchMinKey] = batchMin
		changed := maps.Clone(task.RunSettings)
		changed[beamsetting.Module] = changedBeam
		// The settings were decoded from JSON, so they always encode.
		payload, _ := json.Marshal(map[string]any{"slug": task.Slug, "run_settings": changed})
		flagged = append(flagged, line(task.Slug, value, payload))
	}
	return flagged
}

// ProfileTriageBatchCapReinterpretationID names the change of beam.triage_batch_min to a cap.
// It applies to the hub's run profiles.
const ProfileTriageBatchCapReinterpretationID = "profiles-triage-batch-cap"

// FlagProfileTriageBatchCap flags each block of a hub profiles.yaml whose beam.triage_batch_min is short.
// Short is below the template's value.
// Each line names its block and the command that raises the value, and the bytes come back unchanged.
// A top-level entry that holds no blocks, such as the defaults entry, is passed over.
// The worktrees argument is unused, as the judgement reads the file alone.
func FlagProfileTriageBatchCap(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	return flagProfileBeamValues(existing, beamsetting.TriageBatchMinKey, func(value string) bool { return belowTriageBatchCapDefault(value) },
		func(profile, recipe, value string) string {
			return fmt.Sprintf("%s.%s sets %s: %s, %s; way forward: to let them wait longer, run `lym config profiles --set %s.%s.%s.%s=%d` from the prime",
				profile, recipe, keyName(beamsetting.TriageBatchMinKey), value, triageBatchCapMeaning,
				profile, recipe, beamsetting.Module, beamsetting.TriageBatchMinKey, triageBatchCapDefault)
		})
}

// flagProfileBeamValues flags each scalar value of key that flags answers true for.
// It reads the beam settings of each block of a hub profiles.yaml.
// Each line is what line returns for the block, and the bytes come back unchanged.
func flagProfileBeamValues(existing []byte, key string, flags func(value string) bool, line func(profile, recipe, value string) string) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the profiles config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 {
		return existing, nil, nil, nil
	}
	for profile, recipes := range mappingEntries(document.Content[0]) {
		for recipe, block := range mappingEntries(recipes) {
			for module, settings := range mappingEntries(block) {
				if module != beamsetting.Module {
					continue
				}
				for name, value := range mappingEntries(settings) {
					if name != key || value.Kind != yaml.ScalarNode || !flags(value.Value) {
						continue
					}
					flagged = append(flagged, line(profile, recipe, value.Value))
				}
			}
		}
	}
	return existing, nil, flagged, nil
}

// TriageFilerWaitReinterpretationID names the change that made an immediate beam.triage_cadence hold an agent's notes.
const TriageFilerWaitReinterpretationID = "beam-triage-filer-wait"

// ProfileTriageFilerWaitReinterpretationID names that change for the hub's run profiles.
const ProfileTriageFilerWaitReinterpretationID = "profiles-triage-filer-wait"

// triageFilerWaitMeaning says what an immediate beam.triage_cadence now does.
const triageFilerWaitMeaning = "under which a note a driver run's agent or the intake agent files now waits for that agent, " +
	"up to beam.triage_batch_min"

// triageFilerWaitExample is the beam.triage_batch_min the way forward proposes where the wait is longer.
const triageFilerWaitExample = 30

// setsImmediate reports whether value is beam.triage_cadence's immediate.
func setsImmediate(value any) bool {
	return value == any(beamsetting.TriageCadenceImmediate)
}

// FlagTriageFilerWait flags each beam.yaml in the hub that sets beam.triage_cadence to immediate.
// Under that value a note a driver run's agent or the intake agent files now waits for the agent.
// Each line names the command that sets the wait, and every value is kept.
// The hub's beam.yaml is read, and so are the own files of each worktree it is told.
// A read of a worktree's files that fails is flagged and never fails the reinterpretation.
func FlagTriageFilerWait(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	return flagSetBeamValues(existing, worktrees, beamsetting.TriageCadenceKey, setsImmediate, func(local bool, where string) string {
		return fmt.Sprintf("%s; way forward: to cap the wait at %d minutes where it is longer, run `%s --set %s=%d` %s",
			triageFilerWaitMeaning, triageFilerWaitExample, beamSetCommand(local), beamsetting.TriageBatchMinKey, triageFilerWaitExample, where)
	})
}

// FlagTriageFilerWaitEntries flags the board entries at boardDir whose run_settings set beam.triage_cadence to immediate.
// It judges the entries a note's triage reads: a note that is not done, and a plain project.
// Each line names the command that shortens the wait, and nothing is written.
// A board that cannot be read gives one line saying so.
func FlagTriageFilerWaitEntries(boardDir string) []string {
	return flagNoteTriageEntries(boardDir, beamsetting.TriageCadenceKey, setsImmediate, triageFilerWaitExample,
		func(slug string, value any, payload []byte) string {
			return fmt.Sprintf("the board entry %s sets %s: %v in its run_settings, %s; way forward: to cap the wait at %d minutes where it is longer, run `lym board upsert '%s'`",
				slug, keyName(beamsetting.TriageCadenceKey), value, triageFilerWaitMeaning, triageFilerWaitExample, payload)
		})
}

// FlagProfileTriageFilerWait flags each block of a hub profiles.yaml that sets beam.triage_cadence to immediate.
// Each line names its block and the command that shortens the wait, and the bytes come back unchanged.
// The worktrees argument is unused, as the judgement reads the file alone.
func FlagProfileTriageFilerWait(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	return flagProfileBeamValues(existing, beamsetting.TriageCadenceKey, func(value string) bool { return setsImmediate(value) },
		func(profile, recipe, value string) string {
			return fmt.Sprintf("%s.%s sets %s: %s, %s; way forward: to cap the wait at %d minutes where it is longer, run `lym config profiles --set %s.%s.%s.%s=%d` from the prime",
				profile, recipe, keyName(beamsetting.TriageCadenceKey), value, triageFilerWaitMeaning, triageFilerWaitExample,
				profile, recipe, beamsetting.Module, beamsetting.TriageBatchMinKey, triageFilerWaitExample)
		})
}

// CarryAutonomyFull renames beam.autonomy's unattended to full in the local beam.yaml files of the told worktrees.
// It leaves the prime's local file as it is.
// The local layer is untracked, so each machine of a hub holds its own.
// It returns one line per file rewritten.
// Every unattended that still decides a worktree's value is flagged.
// The prime's local value is flagged with the way forward.
// A value in a worktree's own file is flagged as rewritten by the reconcile walk of that worktree.
// A failed write and a failed read are flagged too.
func CarryAutonomyFull(worktrees []configengine.HubWorktree) (carried, flagged []string) {
	return carryAutonomyRenames(worktrees, renamedAutonomyLevels())
}

// CarryAutonomyLevels renames beam.autonomy's retired off, false and true to halts.
// It rewrites the local beam.yaml files of the told worktrees.
// A boolean in a file is carried as the text of one is.
// It leaves the prime's local file as it is, and reports and flags as CarryAutonomyFull does.
// A file it cannot rewrite is flagged with the command that sets the new level there.
func CarryAutonomyLevels(worktrees []configengine.HubWorktree) (carried, flagged []string) {
	renames := renamedAutonomyBooleans()
	maps.Copy(renames[AutonomyKey], renamedAutonomyOff()[AutonomyKey])
	return carryAutonomyRenames(worktrees, renames)
}

// carryAutonomyRenames renames each beam.autonomy value renames maps in the local beam.yaml files of the told worktrees.
// It leaves the prime's local file as it is, and returns one line per file rewritten.
// Every value renames maps that still decides a worktree's value is flagged.
// A file that cannot be rewritten is flagged with the way forward.
// A marker stops a retry, and the file refuses to load until then.
func carryAutonomyRenames(worktrees []configengine.HubWorktree, renames map[string]map[string]string) (carried, flagged []string) {
	for _, worktree := range worktrees {
		if worktree.Main {
			continue
		}
		dirs := configengine.Dirs{Anchor: worktree.Anchor}
		localFile := configengine.LocalFile(worktree.Anchor, beamsetting.Module)
		// A read that fails here is flagged by the pass over every worktree below.
		value, path, _, err := ownTaskSetting(dirs, AutonomyKey)
		if err != nil || path != localFile {
			continue
		}
		text, isText := renamedText(value)
		replacement, renamed := renames[AutonomyKey][text]
		if !isText || !renamed {
			continue
		}
		pairs := []yamlengine.KV{{Key: AutonomyKey, Value: replacement}}
		if _, err := configengine.Set(dirs, ConfigSpec(), configengine.LayerLocal, pairs); err != nil {
			flagged = append(flagged, fmt.Sprintf("%s could not be rewritten: %v; way forward: run `%s --set %s=%s` in %s",
				localFile, err, beamSetCommand(true), AutonomyKey, replacement, worktreeLabel(worktree)))
			continue
		}
		carried = append(carried, localFile+" "+rewriteLine(AutonomyKey, text, replacement))
	}
	remaining, _ := flagRetiredValues(worktrees, renames)
	return carried, append(flagged, remaining...)
}

// renamedText returns the text a value is matched as against the renamed values of a key.
// A string is its own text and a boolean is "true" or "false", so a YAML or JSON boolean matches as its text does.
// Any other value has none, and the second result is false.
func renamedText(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case bool:
		return strconv.FormatBool(typed), true
	}
	return "", false
}

// ProfilePullRequestModesReinterpretationID names the rename of beam.pull_request's on and merge.
// It applies to the hub's run profiles.
const ProfilePullRequestModesReinterpretationID = "profiles-pull-request-modes"

// ReinterpretProfilePullRequestModes renames beam.pull_request's on and merge in the bytes of a hub profiles.yaml.
// The values sit in the beam settings of each `<profile>.<recipe>` block, and no seed admits the renamed ones.
// It keeps comments and every other key, and returns one rewrote line per replaced value, naming its block.
// A file with no renamed value is returned unchanged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func ReinterpretProfilePullRequestModes(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	return renameProfileValues(existing, renamedModes())
}

// ProfileAutonomyFullReinterpretationID names the rename of beam.autonomy's unattended to full.
// It applies to the hub's run profiles.
const ProfileAutonomyFullReinterpretationID = "profiles-autonomy-full"

// ReinterpretProfileAutonomyFull renames beam.autonomy's unattended to full in the bytes of a hub profiles.yaml.
// The values sit in the beam settings of each `<profile>.<recipe>` block, and no seed admits unattended.
// It keeps comments and every other key, and returns one rewrote line per replaced value, naming its block.
// A file with no renamed value is returned unchanged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func ReinterpretProfileAutonomyFull(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	return renameProfileValues(existing, renamedAutonomyLevels())
}

// ProfileAutonomyLevelsReinterpretationID names the rename of beam.autonomy's false and true to levels.
// It applies to the hub's run profiles.
const ProfileAutonomyLevelsReinterpretationID = "profiles-autonomy-levels"

// ReinterpretProfileAutonomyLevels renames beam.autonomy's false and true to halts.
// It rewrites the bytes of a hub profiles.yaml.
// The values sit in the beam settings of each `<profile>.<recipe>` block, as booleans or as text.
// No seed admits either.
// It keeps comments and every other key, and returns one rewrote line per replaced value, naming its block.
// A file with no renamed value is returned unchanged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func ReinterpretProfileAutonomyLevels(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	return renameProfileValues(existing, renamedAutonomyBooleans())
}

// renameProfileValues replaces each value renames maps in the beam settings of each block of a hub profiles.yaml.
// renames maps a key to its renamed values, each to the value that now means the same.
// It keeps comments and every other key, and returns one rewrote line per replaced value, naming its block.
// A file with no renamed value is returned unchanged, and nothing is ever flagged.
func renameProfileValues(existing []byte, renames map[string]map[string]string) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the profiles config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 {
		return existing, nil, nil, nil
	}
	for profile, recipes := range mappingEntries(document.Content[0]) {
		for recipe, block := range mappingEntries(recipes) {
			for module, settings := range mappingEntries(block) {
				if module != beamsetting.Module {
					continue
				}
				for key, value := range mappingEntries(settings) {
					replacement, renamed := renames[key][value.Value]
					if value.Kind != yaml.ScalarNode || !renamed {
						continue
					}
					rewrote = append(rewrote, profile+"."+recipe+" "+rewriteLine(key, value.Value, replacement))
					setString(value, replacement)
				}
			}
		}
	}
	if len(rewrote) == 0 {
		return existing, nil, nil, nil
	}
	rewritten, err = encodeDocument(&document)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("write the profiles config: %w", err)
	}
	return rewritten, rewrote, nil, nil
}

// mappingEntries yields each key and value node of node in order, and nothing when node is no mapping.
func mappingEntries(node *yaml.Node) iter.Seq2[string, *yaml.Node] {
	return func(yield func(string, *yaml.Node) bool) {
		if node.Kind != yaml.MappingNode {
			return
		}
		for i := 0; i+1 < len(node.Content); i += 2 {
			if !yield(node.Content[i].Value, node.Content[i+1]) {
				return
			}
		}
	}
}

// setString makes the scalar node hold text as a quoted string.
func setString(node *yaml.Node, text string) {
	node.Value = text
	node.Tag = "!!str"
	node.Style = yaml.DoubleQuotedStyle
}

// encodeDocument returns the YAML bytes of document, indented by two spaces.
func encodeDocument(document *yaml.Node) ([]byte, error) {
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(document); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// renamedValues lists every renaming of a per-task value, each mapping a key to its renamed values,
// and each of those to the value that now means the same.
// No layer admits a renamed value, so every place that can hold one is renamed from this one list.
func renamedValues() []map[string]map[string]string {
	return []map[string]map[string]string{renamedModes(), renamedAutonomyLevels(), renamedAutonomyBooleans(), renamedAutonomyOff()}
}

// renamedReplacement reports whether value is a renamed value of key.
// It returns the value that now means the same.
func renamedReplacement(key, value string) (string, bool) {
	for _, renames := range renamedValues() {
		if replacement, renamed := renames[key][value]; renamed {
			return replacement, true
		}
	}
	return "", false
}

// RenameWorktreeValues rewrites each renamed per-task value that the worktree file of the worktree at anchor holds.
// The new value is the one that now means the same, and every other key of the file is kept.
// An older build's account value in beam.account or beam.task_account is renamed too:
// default to auto, and an account number from 1 to 26 to the letter at that position.
// A number whose letter letters lacks is held: it stays as it is, and held is true.
// With holdNumbers every such number is held, whatever letters lists, while default is still renamed.
// A caller sets it when letters is not the committed list.
// That file is tracked with the worktree's records.
// Its beam.autonomy_cells entries of retired rows and levels are folded as planCellFold plans.
// A once-per-hub or once-per-machine marker would pass over a worktree,
// so the hub reconcile runs this on every walk of every worktree and commits the file.
// boardDir is the hub's Bolt checkout, whose default file the worktree file stacks over.
// It returns one line per value rewritten or cell folded, naming the file.
// An absent file, or one with no renamed value or retired cell, is left as it is.
func RenameWorktreeValues(boardDir, anchor string, letters AccountLetterList, holdNumbers bool) (lines []string, held bool, err error) {
	values, err := layerValues(configengine.Dirs{Anchor: anchor}, configengine.LayerWorktree)
	if err != nil {
		return nil, false, err
	}
	path := configengine.ConfigFile(anchor, ConfigSpec().Name)
	var pairs []yamlengine.KV
	for _, renames := range renamedValues() {
		for _, key := range slices.Sorted(maps.Keys(renames)) {
			text, isText := renamedText(values[key])
			replacement, renamed := renames[key][text]
			if !isText || !renamed {
				continue
			}
			pairs = append(pairs, yamlengine.KV{Key: key, Value: replacement})
			lines = append(lines, path+" "+rewriteLine(key, text, replacement))
		}
	}
	for _, key := range accountKeys() {
		old, replacement, letter, renamed := legacyAccountRename(values[key])
		if !renamed {
			continue
		}
		if letter != "" && (holdNumbers || !letters.Holds(letter)) {
			held = true
			continue
		}
		pairs = append(pairs, yamlengine.KV{Key: key, Value: replacement})
		lines = append(lines, path+" "+rewriteLine(key, old, replacement))
	}
	cellPairs, cellUnset, cellLines := foldWorktreeCells(values, path)
	pairs = append(pairs, cellPairs...)
	lines = append(lines, cellLines...)
	if len(pairs) == 0 && len(cellUnset) == 0 {
		return lines, held, nil
	}
	dirs := configengine.Dirs{Anchor: anchor, Board: boardDir}
	if len(cellUnset) > 0 {
		if err := configengine.Unset(dirs, ConfigSpec(), configengine.LayerWorktree, cellUnset); err != nil {
			return nil, false, fmt.Errorf("fold the retired autonomy cells in %s: %w", path, err)
		}
	}
	if len(pairs) == 0 {
		return lines, held, nil
	}
	if _, err := configengine.Set(dirs, ConfigSpec(), configengine.LayerWorktree, pairs); err != nil {
		return nil, false, fmt.Errorf("rename the retired beam values in %s: %w", path, err)
	}
	return lines, held, nil
}

// RenameRunSettingsValues replaces a renamed beam.pull_request or beam.autonomy value in run settings.
// It looks in the beam settings of a board entry's run_settings.
// The replacement is the value that now means the same, and no layer admits the renamed one.
// A beam.pull_request of merge-in has no replacement and is deleted.
// The per-task lookup answers merge-in for a beam's merge task itself.
// It returns the settings and one line per replaced or deleted value.
// Settings with none come back as they were, with no line.
func RenameRunSettingsValues(settings map[string]any) (map[string]any, []string) {
	beam, isMapping := settings[beamsetting.Module].(map[string]any)
	if !isMapping {
		return settings, nil
	}
	var lines []string
	for _, renames := range renamedValues() {
		for key, replacements := range renames {
			value, _ := renamedText(beam[key])
			replacement, renamed := replacements[value]
			if !renamed {
				continue
			}
			beam[key] = replacement
			lines = append(lines, rewriteLine(key, value, replacement))
		}
	}
	if beam[PullRequestKey] == PullRequestMergeIn {
		delete(beam, PullRequestKey)
		lines = append(lines, fmt.Sprintf("%s: %s is dropped, since the per-task lookup answers it for a beam's merge task itself", keyName(PullRequestKey), PullRequestMergeIn))
	}
	return settings, lines
}

// ReinterpretPerTaskSettings carries a hub's beam config across its retired values.
// Those are beam.pull_request's required and beam.land_notice's all and per-task.
// A required beam.pull_request in the hub file becomes review only so that beam.yaml loads.
// It is flagged, since review does not keep what required meant.
// An all beam.land_notice becomes on, and a per-task one becomes off.
// The own beam.yaml files of each worktree it is told are read too.
// A retired value in one is flagged with the way forward, since only the hub file is rewritten.
// A worktree file's beam.pull_request now decides that worktree's own landing,
// and a last line says so when any sets one.
// A read that fails is flagged and never fails the reinterpretation.
// A file with no retired value is returned unchanged.
func ReinterpretPerTaskSettings(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	rewritten, rewrote, flagged, err = rewriteHubFile(existing, retiredReplacements())
	if err != nil {
		return nil, nil, nil, err
	}
	worktreeFlags, pullRequestFiles := flagRetiredValues(worktrees, retiredReplacements())
	if len(pullRequestFiles) > 0 {
		worktreeFlags = append(worktreeFlags, fmt.Sprintf("a worktree file's %s now decides that worktree's own landing, and every task below it inherits it, "+
			"where it once decided the landings into that branch; it is set in %s", keyName(PullRequestKey), strings.Join(pullRequestFiles, ", ")))
	}
	return rewritten, rewrote, append(flagged, worktreeFlags...), nil
}

// rewriteHubFile replaces each value of the hub's beam.yaml bytes that replacements maps.
// It keeps comments and every other key.
// replacements maps a key to its replaced values, each to the value that stands in for it.
// rewrote has one line per replaced value, and flagged one line for each required that review cannot stand in for.
// A file with no replaced value comes back as it was.
func rewriteHubFile(existing []byte, replacements map[string]map[string]string) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the beam config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	mapping := document.Content[0]
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key, value := mapping.Content[i].Value, mapping.Content[i+1]
		replacement, retired := replacements[key][value.Value]
		if value.Kind != yaml.ScalarNode || !retired {
			continue
		}
		rewrote = append(rewrote, rewriteLine(key, value.Value, replacement))
		if key == PullRequestKey && value.Value == retiredPullRequestRequired {
			flagged = append(flagged, fmt.Sprintf("%s: %s is rewritten to %s only so beam.yaml loads, and %s; way forward: %s", keyName(key), value.Value, replacement, requiredLoss, requiredWayForward))
		}
		setString(value, replacement)
	}
	if len(rewrote) == 0 {
		return existing, nil, nil, nil
	}
	rewritten, err = encodeDocument(&document)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("write the beam config: %w", err)
	}
	return rewritten, rewrote, flagged, nil
}

// worktreeLabel names a worktree in a way forward: the prime, or the worktree called by its name.
func worktreeLabel(worktree configengine.HubWorktree) string {
	if worktree.Main {
		return "the prime"
	}
	return "the worktree " + worktree.Name
}

// flagRetiredValues returns one line for each value replacements maps that the own beam.yaml files of the worktrees set.
// A worktree whose files cannot be read gives one line naming the failure, and the rest are still read.
// It also returns the path of each worktree file that sets beam.pull_request, when replacements maps that key.
func flagRetiredValues(worktrees []configengine.HubWorktree, replacements map[string]map[string]string) (flagged, pullRequestFiles []string) {
	for _, worktree := range worktrees {
		label := worktreeLabel(worktree)
		for _, key := range []string{PullRequestKey, LandNoticeKey, AutonomyKey} {
			if _, mapped := replacements[key]; !mapped {
				continue
			}
			value, path, set, err := ownTaskSetting(configengine.Dirs{Anchor: worktree.Anchor}, key)
			if err != nil {
				flagged = append(flagged, fmt.Sprintf("the beam.yaml files of %s could not be read: %v; way forward: fix the file the error names", label, err))
				break
			}
			if !set {
				continue
			}
			if key == PullRequestKey {
				pullRequestFiles = append(pullRequestFiles, path)
			}
			text, isText := renamedText(value)
			if replacement, retired := replacements[key][text]; isText && retired {
				local := path == configengine.LocalFile(worktree.Anchor, beamsetting.Module)
				flagged = append(flagged, retiredFlag(label, path, local, key, text, replacement))
			}
		}
	}
	return flagged, pullRequestFiles
}

// retiredFlag returns the line that flags a retired value at path, with the way forward in the worktree called label.
// local says path is the worktree's local file, which the way forward then writes.
// A renamed value in a worktree's own file is rewritten by the reconcile walk of that worktree,
// so its line names no way forward.
func retiredFlag(label, path string, local bool, key, retired, replacement string) string {
	if _, renamed := renamedReplacement(key, retired); renamed && !local {
		return fmt.Sprintf("%s sets %s: %s, which is retired; the reconcile walk of %s rewrites it to %s and commits the file",
			path, keyName(key), retired, label, replacement)
	}
	opening := fmt.Sprintf("%s sets %s: %s, which is retired, so beam.yaml stops loading there; way forward: run `%s --set %s=%s` in %s",
		path, keyName(key), retired, beamSetCommand(local), key, replacement, label)
	if key == PullRequestKey && retired == retiredPullRequestRequired {
		return fmt.Sprintf("%s to load it again, though %s; %s", opening, requiredLoss, requiredWayForward)
	}
	if key == PullRequestKey && retired == renamedPullRequestOn {
		return opening + ", " + retiredMeaning(key, retired)
	}
	return opening + ", which keeps what it meant"
}

// rewriteLine returns the line that reports a retired value of key as replaced.
func rewriteLine(key, retired, replacement string) string {
	return fmt.Sprintf("%s: %s is retired; it now reads %s, %s", keyName(key), retired, replacement, retiredMeaning(key, retired))
}

// retiredMeaning says what the replacement of the retired value of key does for the hub.
func retiredMeaning(key, retired string) string {
	switch {
	case key == PullRequestKey && retired == retiredPullRequestRequired:
		return "which only lets beam.yaml load, and the flag on required names what it no longer does"
	case key == PullRequestKey && retired == renamedPullRequestOn:
		return "which keeps what on meant, except that the review now ends only on the operator's word whatever " +
			keyName(AutonomyKey) + " says, since no parent review ends it"
	case key == AutonomyKey && (retired == retiredAutonomyOff || retired == "false"):
		return autonomyOffWidening
	case key == PullRequestKey, key == AutonomyKey, key == AccountKey, key == TaskAccountKey:
		return "which keeps what it meant"
	case retired == retiredLandNoticeAll:
		return "so every run still gets the landing notice unless a task or worktree below sets off"
	default:
		return "and each board entry that carried notify_on_land carries " + keyName(LandNoticeKey) + " on, so the same runs still get the notice"
	}
}

// CarryBeamTaskSettings writes the beam settings that the board's entries hold into the local layer of their worktrees.
// An entry's settings are the beam.pull_request and beam.land_notice of its beam run settings,
// and its retired pull_request and notify_on_land entry keys while a save has not dropped them.
// A renamed beam.pull_request value is carried as the value that now means the same.
// A merge-in is not carried, since no layer takes it.
// They go into the worktree named after the entry, among worktrees, and a project's into its own worktree.
// A setting the worktree's own files already set is left as it is.
// It returns one line per setting written.
// A failed read of a worktree's files and a failed write are flagged lines.
// So is an entry whose retired pull_request entry key is off, which is not carried.
// The error is set only when the board cannot be read, so a caller may try again.
func CarryBeamTaskSettings(boardDir string, worktrees []configengine.HubWorktree) (carried, flagged []string, err error) {
	entries, err := boardengine.BeamSettingsByEntry(boardDir)
	if err != nil {
		return nil, nil, fmt.Errorf("read the beam settings of the board in %s: %w", boardDir, err)
	}
	for _, worktree := range worktrees {
		entry, held := entries[worktree.Name]
		if worktree.Main || !held {
			continue
		}
		label := worktreeLabel(worktree)
		settings := maps.Clone(entry.Set)
		if entry.RetiredOff {
			settings[PullRequestKey] = PullRequestOff
		}
		if replacement, renamed := renamedModes()[PullRequestKey][settings[PullRequestKey]]; renamed {
			settings[PullRequestKey] = replacement
		}
		if settings[PullRequestKey] == PullRequestMergeIn {
			delete(settings, PullRequestKey)
		}
		dirs := configengine.Dirs{Anchor: worktree.Anchor}
		for _, key := range slices.Sorted(maps.Keys(settings)) {
			_, _, set, err := ownTaskSetting(dirs, key)
			if err != nil {
				flagged = append(flagged, fmt.Sprintf("the beam.yaml files of %s could not be read, so the board entry's %s: %s is not carried: %v; way forward: fix the file the error names, then run `lym config beam --set %s=%s` in %s",
					label, keyName(key), settings[key], err, key, settings[key], label))
				continue
			}
			if set {
				continue
			}
			if key == PullRequestKey && entry.RetiredOff {
				flagged = append(flagged, fmt.Sprintf("the board entry of %s asked for %s off, which is not carried: under a required or merge parent it still opened a pull request; way forward: run `lym config beam --set %s=%s` in %s to land it with no pull request",
					worktree.Name, keyName(key), key, settings[key], label))
				continue
			}
			pairs := []yamlengine.KV{{Key: key, Value: settings[key]}}
			if _, err := configengine.Set(dirs, ConfigSpec(), configengine.LayerLocal, pairs); err != nil {
				flagged = append(flagged, fmt.Sprintf("the board entry of %s carried %s: %s, which could not be written to its worktree: %v; way forward: run `lym config beam --set %s=%s` in %s",
					worktree.Name, keyName(key), settings[key], err, key, settings[key], label))
				continue
			}
			carried = append(carried, fmt.Sprintf("the board entry of %s carried %s: %s, now set in %s's local beam.yaml", worktree.Name, keyName(key), settings[key], worktree.Name))
		}
	}
	return carried, flagged, nil
}
