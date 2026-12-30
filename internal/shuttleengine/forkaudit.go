// forkaudit.go defines the provider-invariant value types a fork-authorized run's audit surfaces:
// ForkAudit summarizes the parent session's own fork-spawning behavior,
// and ForkReport summarizes one subagent's transcript, a fork's or a fresh subagent's.

package shuttleengine

// ForkAudit summarizes fork-spawning behavior in a fork-authorized run's parent session.
// The parent facts cover the transcripts of every id the run's session had, oldest first,
// and a call that several of them hold counts once.
// Forks holds one report per subagent of the session, fork or fresh, whether the session or a subagent spawned it.
type ForkAudit struct {
	Forks              []ForkReport // In discovery order.
	SpawnCalls         int          // Agent tool invocations in parent's transcripts (attempts, not confirmations).
	NamedForkSpawns    int          // SpawnCalls with a name parameter whose subagent type is the fork type (defect signal; a named fork loses its inherited context).
	ParentWriteCalls   int          // Write/Edit/NotebookEdit tool_use blocks in parent's transcripts.
	ParentWrites       []string     // File paths of every parent Write/Edit/NotebookEdit block, in transcript order.
	ParentBashCommands []string     // Verbatim Bash commands in parent's transcripts.
	// ParentRefusedBashCalls holds the indexes into ParentBashCommands of the calls a hook refused, so they never ran.
	ParentRefusedBashCalls []int
	// Target is what became of the spec's ForkTargetDir while the forks ran, nil when its state was never recorded.
	// The run fills it, not the engine.
	Target *ForkTarget
}

// ForkReport summarizes one subagent's transcript: what it attempted and whether it produced a final report.
// FreshSubagent separates a subagent started with a fresh context from a fork.
// A fresh subagent is briefed by the parent like a delegate; a fork inherits the parent's context.
// A transcript whose kind the provider does not record reads as a fork.
// ForkReport only carries facts.
type ForkReport struct {
	TranscriptPath string         // Path to the subagent's transcript file.
	AgentCalls     int            // Agent tool_use attempts inside the subagent's transcript (counted even when denied; defect signal).
	WriteCalls     int            // Write/Edit/NotebookEdit tool_use attempts no hook refused (defect signal; forks expected to review, not mutate).
	WritePaths     []string       // File paths of every Write/Edit/NotebookEdit block WriteCalls counts, in transcript order (analog of ForkAudit.ParentWrites).
	BashCommands   []string       // Every Bash tool_use command string in the subagent's transcript, verbatim and in order.
	ToolCalls      map[string]int // Tool_use count keyed by tool name.
	ReportReturned bool           // Whether fork produced a final assistant message ("report returned" signal).
	// TargetWritePaths holds the WritePaths that lie in the run's target, relative to its root with forward slashes.
	// The run fills it, not the engine.
	TargetWritePaths []string
	// RefusedBashCalls holds the indexes into BashCommands of the calls a hook refused, so they never ran.
	RefusedBashCalls []int
	// FreshSubagent is true for a subagent started with a fresh context and false for a fork.
	FreshSubagent bool
	// SpawnerTranscriptPath is the spawning subagent's TranscriptPath, empty when the parent session spawned this one.
	SpawnerTranscriptPath string
}
