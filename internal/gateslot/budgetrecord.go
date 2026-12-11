// budgetrecord.go holds the package time budget findings and notices a tier run record keeps.

package gateslot

// BudgetFinding is one Go test package that ran over its time budget in a tier run and in that run's budget re-run.
// A re-run that judged no time leaves the first run's time standing.
// A farm run's re-run that neither the farm nor this machine could run is the exception: it makes no finding.
type BudgetFinding struct {
	Package string `json:"package"`
	// BudgetSec is the budget the package was judged against.
	BudgetSec int `json:"budget_sec"`
	// Exempt says the budget is the package's own gate.package_budget_exempt entry rather than the default.
	Exempt bool `json:"exempt,omitempty"`
	// FirstSeconds is the package's time in the tier run, and FirstHost the machine it ran on.
	FirstSeconds float64 `json:"first_seconds"`
	FirstHost    string  `json:"first_host"`
	// RerunSeconds is the package's time in the re-run, and RerunHost the machine it ran on; unset when RerunVoid is set.
	RerunSeconds float64 `json:"rerun_seconds,omitempty"`
	RerunHost    string  `json:"rerun_host,omitempty"`
	// RerunVoid says why the re-run judged no time of the package, such as a kill or a failed test; empty when it did.
	RerunVoid string `json:"rerun_void,omitempty"`
	// SlowestTests are the slowest top-level tests of the measurement whose time counted, slowest first.
	SlowestTests []TestTime `json:"slowest_tests,omitempty"`
}

// TestTime is one top-level test's elapsed time in a tier run.
type TestTime struct {
	Test    string  `json:"test"`
	Seconds float64 `json:"seconds"`
}

// The kinds of a BudgetNotice.
const (
	// BudgetNoticeUntouched is a package over its budget that the change under test touches no file of, so it passes.
	BudgetNoticeUntouched = "untouched"
	// BudgetNoticeRerunUnder is a touched package over its budget whose re-run came in within it, so it passes.
	BudgetNoticeRerunUnder = "rerun-under"
	// BudgetNoticeRerunVoid is a touched package over its budget on the farm whose re-run neither machine could run,
	// so its time is unconfirmed and makes no finding.
	BudgetNoticeRerunVoid = "rerun-void"
	// BudgetNoticeRerunLoaded is a touched package over its budget in both runs on a host other work kept half busy.
	// Its time is unconfirmed and makes no finding.
	BudgetNoticeRerunLoaded = "rerun-loaded"
	// BudgetNoticeDroppable is an exempt package a whole-tree call of the finalize or adopt key measured within the default.
	// Its exemption can go.
	BudgetNoticeDroppable = "droppable"
)

// BudgetNotice is one Go test package whose time a tier run reports without failing on it.
type BudgetNotice struct {
	Package string `json:"package"`
	// Kind is one of the BudgetNotice kinds, such as BudgetNoticeUntouched.
	Kind string `json:"kind"`
	// Seconds is the package's time in the tier run, and Host the machine it ran on.
	Seconds float64 `json:"seconds"`
	Host    string  `json:"host"`
	// RerunSeconds and RerunHost are its re-run time and machine, set for BudgetNoticeRerunUnder and BudgetNoticeRerunLoaded.
	RerunSeconds float64 `json:"rerun_seconds,omitempty"`
	RerunHost    string  `json:"rerun_host,omitempty"`
	// HostBusyShare is the share of the re-run host's CPU time other work kept busy, set for BudgetNoticeRerunLoaded alone.
	HostBusyShare float64 `json:"host_busy_share,omitempty"`
	// RerunVoid says why the budget re-run judged no time of it, set for BudgetNoticeRerunVoid alone.
	RerunVoid string `json:"rerun_void,omitempty"`
	// BudgetSec is the budget the package was judged against, its exemption's for BudgetNoticeDroppable.
	BudgetSec int `json:"budget_sec"`
	// Exempt says BudgetSec is the package's own gate.package_budget_exempt entry.
	Exempt bool `json:"exempt,omitempty"`
}
