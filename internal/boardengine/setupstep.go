// setupstep.go holds the setup step: a note naming what an orch does before the work of a goal project can go on.

package boardengine

// SetupHeading opens, in the body of a setup step, what to do, who may do it and how to check it.
const SetupHeading = "## Setup step"

// IsSetupStep reports whether entry is a setup step:
// a note marked as needed for the goal whose body holds SetupHeading, and no operator step.
// Closing it done ends every wait on it.
func IsSetupStep(entry Task) bool {
	if entry.Kind != KindNote || entry.GoalNeed != GoalNeedNeeded || isUserStep(entry) {
		return false
	}
	start, _ := sectionSpan(entry.Body, SetupHeading)
	return start >= 0
}
