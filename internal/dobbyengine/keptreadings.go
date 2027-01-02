// keptreadings.go holds the readings a tick makes beside its run listing and keeps for the ticks after it.
// Each costs more with every run or note, so a tick makes again only those its changes may have touched.

package dobbyengine

import (
	"fmt"
	"slices"
)

// keptReadings holds the readings made since the last tick that read every run.
// The zero value holds none.
type keptReadings struct {
	// usable reports whether the tick in flight may use the kept readings in place of its own.
	usable bool
	// notes are the board's open notes, once notesRead is true.
	notes     []NoteView
	notesRead bool
	// foreignWaitsRead reports whether the waits on other hubs' entries were read and told.
	foreignWaitsRead bool
	// landed and machineLanded are the landings of the dobby's runs and of every run, once landingsRead is true.
	landed, machineLanded []string
	landingsRead          bool
	// hubSlots is the hub's cap on runs in flight and what fills it beside the dobby's own, once hubSlotsRead is true.
	hubSlots     HubSlots
	hubSlotsRead bool
	// watchLevels and landNotices hold the watch level and the landing-notice setting of each run they were read for.
	watchLevels map[string]string
	landNotices map[string]bool
}

// reuseReadings lets the tick in flight use the kept readings that a change of the runs named cannot have touched.
// A change of a run may end the wait of the notes it filed.
// So notes that wait on the agent that filed them are read again after any change.
// The kept landings stay here, since whether they still hold turns on what the runs named now read as.
func (d *daemon) reuseReadings(named []string) {
	d.kept.usable = true
	for _, slug := range named {
		delete(d.kept.watchLevels, slug)
		delete(d.kept.landNotices, slug)
	}
	if len(named) == 0 {
		return
	}
	d.kept.hubSlotsRead = false
	if slices.ContainsFunc(d.kept.notes, func(note NoteView) bool { return note.FilerInFlight }) {
		d.kept.notesRead = false
	}
}

// readHubSlots returns the hub's cap on runs in flight and what fills it beside the dobby's own runs.
// A slot freed or taken by a lock alone, or an edit of the cap, shows only once a tick lists every run.
func (d *daemon) readHubSlots() (HubSlots, error) {
	if !d.kept.usable || !d.kept.hubSlotsRead {
		slots, err := d.deps.HubSlots()
		if err != nil {
			return HubSlots{}, err
		}
		d.kept.hubSlots, d.kept.hubSlotsRead = slots, true
	}
	return d.kept.hubSlots, nil
}

// readNotes returns the board's open notes, in a slice the caller may change.
func (d *daemon) readNotes() ([]NoteView, error) {
	if !d.kept.usable || !d.kept.notesRead {
		notes, err := d.deps.Triage.Notes()
		if err != nil {
			return nil, err
		}
		d.kept.notes, d.kept.notesRead = notes, true
	}
	return slices.Clone(d.kept.notes), nil
}

// readLandings returns the slugs of the dobby's runs that landed on this machine, and those of every run that did.
// The second is nil while the dobby is given no such landings.
func (d *daemon) readLandings() (landed, machineLanded []string, err error) {
	if d.kept.usable && d.kept.landingsRead {
		return d.kept.landed, d.kept.machineLanded, nil
	}
	if landed, err = d.deps.Landings(); err != nil {
		return nil, nil, fmt.Errorf("read the landings: %w", err)
	}
	if d.deps.MachineLandings != nil {
		if machineLanded, err = d.deps.MachineLandings(); err != nil {
			return nil, nil, fmt.Errorf("read the machine's landings: %w", err)
		}
	}
	d.kept.landed, d.kept.machineLanded, d.kept.landingsRead = landed, machineLanded, true
	return landed, machineLanded, nil
}

// readWatchLevel returns the watch level that the settings give the run slug.
func (d *daemon) readWatchLevel(slug string) (string, error) {
	return readRunSetting(d.kept.usable, &d.kept.watchLevels, slug, d.deps.RunWatch.Level)
}

// readLandNotice reports whether the settings ask for a landing notice of the run slug.
func (d *daemon) readLandNotice(slug string) (bool, error) {
	return readRunSetting(d.kept.usable, &d.kept.landNotices, slug, d.deps.LandNotice)
}

// readRunSetting returns the setting of the run slug that kept holds, when usable is true and it holds one.
// Otherwise it returns what read gives and keeps it.
func readRunSetting[T any](usable bool, kept *map[string]T, slug string, read func(slug string) (T, error)) (T, error) {
	if value, held := (*kept)[slug]; usable && held {
		return value, nil
	}
	value, err := read(slug)
	if err != nil {
		return value, err
	}
	if *kept == nil {
		*kept = map[string]T{}
	}
	(*kept)[slug] = value
	return value, nil
}

// changesLandings reports whether the runs named may have changed which runs have landed since kept was read.
// That is so when one of them is in only one of kept and fresh, does not read, or stands elsewhere against its Land row.
// A run in neither is another worktree's, whose landing shows once every run is listed again.
func changesLandings(kept []RunView, named []string, fresh []RunView) bool {
	return slices.ContainsFunc(named, func(slug string) bool {
		hasSlug := func(run RunView) bool { return run.Slug == slug }
		before, after := slices.IndexFunc(kept, hasSlug), slices.IndexFunc(fresh, hasSlug)
		if before < 0 || after < 0 {
			return before >= 0 || after >= 0
		}
		was, is := kept[before], fresh[after]
		return is.Unread != "" || is.PastLand != was.PastLand || is.Landed != was.Landed
	})
}
