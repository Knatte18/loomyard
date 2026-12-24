// forkaudit.go defines the provider-invariant value types a fork-authorized run's audit surfaces:
// ForkAudit summarizes the parent session's own fork-spawning behavior,
// and ForkReport summarizes one subagent's transcript, a fork's or a fresh subagent's.
// Both are plain value types with no methods.
// The engine fills them from each provider's transcript format.
// This package holds no provider-specific knowledge,
// and the caller interprets the counts against its own policy.

package shuttleengine

// ForkAudit summarizes fork-spawning behavior in a fork-authorized run's parent session.
// It counts Agent tool invocations (SpawnCalls) and named spawns (NamedSpawns).
// A named spawn is a defect signal, since named forks lose inherited context;
// NamedForkSpawns counts the named spawns that are forks, leaving out a named fresh subagent.
// Forks holds one report per subagent of the session, fork or fresh, whether the session or a subagent spawned it.
type ForkAudit struct {
	Forks              []ForkReport // One ForkReport per subagent, in discovery order.
	SpawnCalls         int          // Agent tool invocations in parent's transcript (attempts, not confirmations).
	NamedSpawns        int          // SpawnCalls with a name parameter (defect signal; named forks lose inherited context).
	NamedForkSpawns    int          // NamedSpawns whose subagent type is the fork type (a named fresh subagent, or a named call that records no subagent type, is not counted).
	ParentWriteCalls   int          // Write/Edit/NotebookEdit tool_use blocks in parent's transcript (policy interpretation is caller's).
	ParentWrites       []string     // File paths of every parent Write/Edit/NotebookEdit block, in transcript order (caller's policy for interpretation).
	ParentBashCommands []string     // Verbatim Bash commands in parent's transcript.
	// Target is what became of the spec's ForkTargetDir while the forks ran, nil when its state was never recorded.
	// The run fills it, not the engine.
	Target *ForkTarget
}

// ForkReport summarizes one subagent's transcript: what it attempted and whether it produced a final report.
// FreshSubagent separates a subagent started with a fresh context from a fork.
// A fresh subagent is briefed by the parent like a delegate; a fork inherits the parent's context.
// A transcript whose kind the provider does not record reads as a fork.
// Policy over these fields is the caller's job.
// For example, the caller decides whether a push or a nested Agent call is an error.
// ForkReport only carries facts.
type ForkReport struct {
	TranscriptPath string         // Path to the subagent's transcript file (engine locates per provider layout).
	AgentCalls     int            // Agent tool_use attempts inside the subagent's transcript (counted even when denied; defect signal).
	WriteCalls     int            // Write/Edit/NotebookEdit tool_use attempts (defect signal; forks expected to review, not mutate).
	WritePaths     []string       // File paths of every fork Write/Edit/NotebookEdit block, in transcript order (analog of ForkAudit.ParentWrites).
	BashCommands   []string       // Every Bash tool_use command string in the subagent's transcript, verbatim and in order (caller classifies mutating or disallowed).
	ToolCalls      map[string]int // Tool_use count keyed by tool name (caller inspects unusual volume).
	ReportReturned bool           // Whether fork produced a final assistant message ("report returned" signal).
	// FreshSubagent is true for a subagent started with a fresh context and false for a fork.
	FreshSubagent bool
	// SpawnerTranscriptPath is the spawning subagent's TranscriptPath, empty when the parent session spawned this one.
	SpawnerTranscriptPath string
}
