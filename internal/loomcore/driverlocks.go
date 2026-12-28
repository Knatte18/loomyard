// driverlocks.go decides what `lym loom resume` does with a run's driver, by the run's state and its locks.

package loomcore

// ResumeFacts are the facts about a run that is not done and may take the halted path, for `lym loom resume`.
type ResumeFacts struct {
	// Running reports whether the run's status reads running.
	Running bool
	// RunLockHeld and DriverLockHeld report whether the run lock and the driver lock are held.
	RunLockHeld, DriverLockHeld bool
	// DriverWaiting reports whether a driver holding its driver lock waits out a network failure.
	// It is read only for a run that is not running.
	DriverWaiting bool
}

// ResumeStep is what `lym loom resume` does for a run.
type ResumeStep int

const (
	// ResumeAlreadyRunning answers that the run is already running, which its working driver drives.
	ResumeAlreadyRunning ResumeStep = iota
	// ResumeDriverWaiting answers at once, naming the driver's wait, and changes nothing.
	ResumeDriverWaiting
	// ResumeRunLockBusy refuses while a driver finishes its post-run work under the run lock.
	ResumeRunLockBusy
	// ResumeDriverLockBusy refuses while a driver still settles the stop under its driver lock.
	ResumeDriverLockBusy
	// ResumeNoDriver spawns a driver for a halted run, and refuses a running one.
	ResumeNoDriver
)

// ResumeStepOf returns what `lym loom resume` does for the run f describes.
// A running run with a held lock is already running.
// A halted run is answered while its driver waits out a network failure.
// It is refused while a lock is held, since its driver has not parked.
// A run with no held lock has no driver.
func ResumeStepOf(f ResumeFacts) ResumeStep {
	switch {
	case f.Running && (f.RunLockHeld || f.DriverLockHeld):
		return ResumeAlreadyRunning
	case f.Running:
		return ResumeNoDriver
	case f.DriverWaiting:
		return ResumeDriverWaiting
	case f.RunLockHeld:
		return ResumeRunLockBusy
	case f.DriverLockHeld:
		return ResumeDriverLockBusy
	}
	return ResumeNoDriver
}
