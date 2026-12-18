// driverstrand.go decides what `lym loom start` and `lym loom resume` do with a run's driver.
// The verbs read the run's locks, its driver strand and its park marker, and act on the choice.

package loomcore

// ResumeFacts is what `lym loom resume` read of a run that is not done and may take the halted path.
type ResumeFacts struct {
	// Running reports whether the run's status reads running.
	Running bool
	// DriverLive reports whether reed holds a live driver strand for the run that is not retiring.
	DriverLive bool
	// RunLockHeld and DriverLockHeld report whether a driver holds the run lock or a Go driver its driver lock.
	RunLockHeld, DriverLockHeld bool
	// DriverWaiting reports whether a Go driver holding its driver lock waits out a network failure.
	// It is read only for a run that is not running.
	DriverWaiting bool
}

// ResumeStep is what `lym loom resume` does for a run.
type ResumeStep int

const (
	// ResumeAlreadyRunning answers that the run is already running, which its working driver drives.
	ResumeAlreadyRunning ResumeStep = iota
	// ResumeDriverWaiting answers at once, naming the Go driver's wait, and changes nothing.
	ResumeDriverWaiting
	// ResumeRunLockBusy refuses while a driver finishes its post-run work under the run lock.
	ResumeRunLockBusy
	// ResumeDriverLockBusy refuses while a Go driver still settles the stop under its driver lock.
	ResumeDriverLockBusy
	// ResumeNoLiveDriver spawns a Go driver for a halted go-seeded run, and refuses any other run.
	ResumeNoLiveDriver
	// ResumeWakeParked wakes the live driver once its park marker shows it parked.
	ResumeWakeParked
)

// ResumeStepOf returns what `lym loom resume` does for the run f describes.
// A running run whose driver or a lock shows it working is already running.
// A halted run is answered while a Go driver waits out a network failure.
// It is refused while a lock is held, since its driver has not parked.
// A run with no live driver strand gets none woken.
func ResumeStepOf(f ResumeFacts) ResumeStep {
	if f.Running {
		if f.DriverLive || f.RunLockHeld || f.DriverLockHeld {
			return ResumeAlreadyRunning
		}
	} else {
		switch {
		case f.DriverWaiting:
			return ResumeDriverWaiting
		case f.RunLockHeld:
			return ResumeRunLockBusy
		case f.DriverLockHeld:
			return ResumeDriverLockBusy
		}
	}
	if !f.DriverLive {
		return ResumeNoLiveDriver
	}
	return ResumeWakeParked
}

// NoLiveDriverRefusal returns the refusal of `lym loom resume` for a run with no driver to wake.
// Its way forward depends on what reed's directory holds for the driver strand: none, a retiring one or a dead one.
// start and resume are the verbs the way forward names.
func NoLiveDriverRefusal(driverFound, retiring bool, start, resume string) string {
	const head = "loom resume: the run has no live driver to wake, and resume starts none; "
	switch {
	case driverFound && retiring:
		return head + `its driver strand is retiring, so run "` + start + `" in the task worktree, which removes the retiring strand and spawns a fresh driver`
	case driverFound:
		return head + `its driver strand is dead, so run "lym batten run <slug>" from the prime when no batten run is watching the child, which brings the driver back, then run "` + resume + `" again; ` +
			`run "` + start + `" in the task worktree when a batten run is already watching or its revive failed`
	}
	return head + `reed holds no driver strand for it, so run "` + start + `" in the task worktree`
}

// StartStrandFacts is what `lym loom start` read of a run's driver before it spawns, wakes or leaves one.
type StartStrandFacts struct {
	// MustSpawn reports whether no driver is alive to drive the run, so a spawn is due.
	MustSpawn bool
	// RunLockHeld and DriverLockHeld report whether a driver holds the run lock or a Go driver its driver lock.
	RunLockHeld, DriverLockHeld bool
	// StrandLive reports whether reed holds a live driver strand for the run.
	StrandLive bool
	// MarkerPresent reports whether the run's park marker is on disk.
	MarkerPresent bool
}

// ParkedLive reports whether the live driver strand has parked, so start wakes it with the resume line.
func (f StartStrandFacts) ParkedLive() bool {
	return !f.MustSpawn && f.StrandLive && f.MarkerPresent
}

// PostRunWorkHolds reports whether a held run lock may be a driver's post-run work over a halted run.
// Start then wakes no parked driver under it, and with no driver alive a success would put none to work.
func (f StartStrandFacts) PostRunWorkHolds() bool {
	return f.RunLockHeld && (f.ParkedLive() || (!f.StrandLive && !f.DriverLockHeld))
}

// PutsDriverToWork reports whether start puts a driver to work, by a spawn or by waking a parked one.
// Both refuse over an unfinished merge.
func (f StartStrandFacts) PutsDriverToWork() bool {
	return f.MustSpawn || f.ParkedLive()
}

// DriverAtWork reports whether a driver works the run, or is still parking, and start leaves it alone.
// A run halted at a hand-back then reads as a driver between its stop and its park.
func (f StartStrandFacts) DriverAtWork() bool {
	return !f.PutsDriverToWork() && (f.StrandLive || f.DriverLockHeld)
}
