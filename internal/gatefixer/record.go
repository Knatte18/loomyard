// record.go declares the record a caller keeps of one spawned fixer strand and the store seam it keeps it in.

package gatefixer

// The statuses a Record takes once its fixer ends; a live record has none.
const (
	// StatusRunning is what a wait reports when it elapsed before the fixer ended.
	StatusRunning = "running"
	// StatusDone is the status of a fixer that wrote its reply file.
	StatusDone = "done"
	// StatusDead is the status of a fixer that ended without a reply, for a DeadReason.
	StatusDead = "dead"
)

// The reasons a fixer ends dead.
const (
	// DeadReasonAsking is a fixer whose newest turn ended with no reply written.
	DeadReasonAsking = "asking"
	// DeadReasonTimeout is a fixer still without a reply when its timeout passed.
	DeadReasonTimeout = "timeout"
	// DeadReasonDied is a fixer whose strand is gone.
	DeadReasonDied = "died"
	// DeadReasonInterrupted is a fixer whose start was cut off.
	// It is also one whose strand is gone and whose shuttle run lym recorded as interrupted.
	// A machine stop or a killed pane leaves a run recorded as interrupted.
	DeadReasonInterrupted = "interrupted"
)

// The verdicts of the gate judged over a fixer's finished tree, which a terminal Record keeps.
const (
	// VerdictPassed is a gate that passed over the fixer's tree.
	VerdictPassed = "passed"
	// VerdictPending is a gate that reached no verdict yet over the fixer's tree.
	VerdictPending = "pending"
	// VerdictHandedBack is a gate that still failed, so its findings and the fixer's reply went back to the writer.
	VerdictHandedBack = "handed-back"
	// VerdictTerminal is a gate whose failure ends the run.
	VerdictTerminal = "terminal"
)

// Record is what a caller keeps of one spawned fixer strand.
// A record is live while Status is empty.
type Record struct {
	// StrandGUID identifies the reed strand the fixer runs in.
	StrandGUID string `json:"strandGuid"`
	// SessionID and Engine identify the fixer's session and the engine it ran under.
	SessionID string `json:"sessionId,omitempty"`
	Engine    string `json:"engine,omitempty"`
	// SpawnedAt is the time in RFC 3339 from which the timeout runs.
	// It is when the strand was made, and once the provider is up, when it came up.
	SpawnedAt string `json:"spawnedAt"`
	// ShuttleRunDir is the fixer's shuttle run directory, removed once the fixer is done.
	ShuttleRunDir string `json:"shuttleRunDir,omitempty"`
	// EventsPath and EventsOffset locate the fixer's turn events after its skill-load turns.
	EventsPath   string `json:"eventsPath,omitempty"`
	EventsOffset int64  `json:"eventsOffset,omitempty"`
	// ReportPath and ReplyPath are the report the fixer reads and the reply file it writes.
	ReportPath string `json:"reportPath,omitempty"`
	ReplyPath  string `json:"replyPath,omitempty"`
	// Status is empty while the fixer runs, then StatusDone or StatusDead.
	Status string `json:"status,omitempty"`
	// DeadReason is set only when Status is StatusDead.
	DeadReason string `json:"deadReason,omitempty"`
	// EndedAt is when the fixer ended, in RFC 3339.
	// It is empty while the fixer runs, and on a fixer whose wait failed before its end was read.
	EndedAt string `json:"endedAt,omitempty"`
	// Verdict is the gate's judgment over the fixer's finished tree, empty until a gate judged over it.
	// A fixer replaced after an interruption keeps none.
	Verdict string `json:"verdict,omitempty"`
}

// Store is the caller's store of fixer records.
type Store interface {
	// Live returns the newest record with no terminal status, and nil when there is none.
	Live() (*Record, error)
	// Save appends rec, or rewrites the record of rec.StrandGUID.
	Save(rec *Record) error
	// Discard drops the record of the strand guid, whose start failed, so that it is never live again.
	// A store with no such record stays as it is.
	Discard(guid string) error
}
