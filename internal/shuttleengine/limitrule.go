// limitrule.go holds the usage-limit choice as pure functions over facts the caller has already read:
// whether the engine's account switch is asked, and what the run does with its answer.

package shuttleengine

// limitFacts is what a run knows about a turn end it may give to the account switch.
type limitFacts struct {
	// switcher reports that the engine has an account switch.
	switcher bool
	// needsReader reports that the caller reads the turn end through the engine's activity reading.
	needsReader bool
	// reader reports that the engine has the activity reading.
	reader bool
	// covered reports that a pause covers the run.
	covered bool
	// limited reports that the turn end reads as a usage limit.
	limited bool
	// switchFailed reports that the asked switch returned an error.
	switchFailed bool
	// relaunch reports that the switch answered that the session is to be relaunched.
	relaunch bool
	// declined reports that the relaunch never began.
	declined bool
}

// limitAsksSwitch reports whether the account switch is asked about the turn end.
func limitAsksSwitch(f limitFacts) bool {
	return f.switcher && (!f.needsReader || f.reader) && !f.covered && f.limited
}

// limitActionOf maps an asked switch's answer to what the run does with the turn end.
func limitActionOf(f limitFacts) limitAction {
	switch {
	case f.switchFailed || f.declined:
		return limitUnhandled
	case f.relaunch:
		return limitSwitched
	default:
		return limitWaits
	}
}
