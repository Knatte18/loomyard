// table.go holds the closed list of the lym commands that may leave a tent, with the roles and the words of each.

package tentdoor

import (
	"slices"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/samplerengine"
)

// Kind says what a flag's value or an argument may be.
type Kind int

const (
	// None takes no value; a command whose arguments are of this kind takes none.
	None Kind = iota
	// Switch is a flag that is true or false.
	Switch
	// Count is a switch that counts how often it is given.
	Count
	// InputSwitch is a switch that has the command read its input.
	InputSwitch
	// Text is any text.
	Text
	// Word is a text that opens with no dash.
	Word
	// OwnPath is a path, or a pattern of paths, in the folders the caller may name.
	OwnPath
	// OwnSlug is the slug of the caller's own task, and any slug for an orch.
	OwnSlug
	// Entry is a JSON object that names one board entry.
	Entry
	// Entries is a JSON object whose "tasks" each name a board entry.
	Entries
	// TextOrInput is a text, or "-" for the input.
	TextOrInput
	// Content is a file whose content goes out as the input, so that outside it is "-", or empty when the call named no file.
	Content
)

// Access says whose calls may give a flag.
type Access int

const (
	// Open is a flag for every role that may use the command.
	Open Access = iota
	// OrchOnly is a flag for an orch alone.
	OrchOnly
	// Barred is a flag that no call out of a tent may give.
	Barred
)

// Flag is one flag of a command on the list.
type Flag struct {
	Name string
	// Short is the one-letter form, empty for none.
	Short  string
	Kind   Kind
	Access Access
	// Instead is the way forward of whoever may not give the flag, empty for an open one.
	Instead string
}

// roleRule says which roles may use a command.
type roleRule struct {
	// anyAgent admits every agent, and with inRun set only those of a task's worktree.
	anyAgent, inRun bool
	// but holds the roles that anyAgent does not admit.
	but []string
	// named admits these roles, whatever the other fields say.
	named []string
}

// Row is one command that may leave a tent.
type Row struct {
	// Command is the command's words after `lym`, such as "board upsert".
	Command string
	// Argument is what each argument of the command may be.
	Argument Kind
	Flags    []Flag
	// ReadsInput marks a command that always reads its input.
	ReadsInput bool
	// RunsCode marks a command that builds or runs what its caller can write.
	RunsCode bool
	roles    roleRule
}

// boardKeepers are the roles whose work is the whole board.
var boardKeepers = []string{agentname.RoleOrch, agentname.RoleTriage, agentname.RoleBoardTidy, intakeagent.Role}

// deskRoles are the helper roles that build and test nothing.
var deskRoles = []string{agentname.RoleTriage, intakeagent.Role, string(agentconfig.RoleFriction)}

var (
	everyAgent  = roleRule{anyAgent: true}
	builders    = roleRule{anyAgent: true, but: deskRoles}
	runAgents   = roleRule{anyAgent: true, inRun: true, but: slices.Concat(boardKeepers, deskRoles)}
	keepers     = roleRule{named: boardKeepers}
	orch        = roleRule{named: []string{agentname.RoleOrch}}
	intake      = roleRule{named: []string{intakeagent.Role, agentname.RoleOrch}}
	intakeAlone = roleRule{named: []string{intakeagent.Role}}
	arbiter     = roleRule{named: []string{loomengine.ArbiterRole, agentname.RoleOrch}}
	sampler     = roleRule{named: []string{samplerengine.Role}}
	raddle      = roleRule{named: []string{agentname.RoleRaddle}}
	costReaders = roleRule{named: []string{agentname.RoleRaddle, agentname.RoleOrch}}
	// planWriters write the cards of a plan: its authors, the fixer of its review and the fixer of its gate.
	planWriters = roleRule{named: []string{
		loomengine.PlanRole, loomengine.PartsPlanRole, burlerengine.FixChairRole(loomengine.PlanRole), gatefixer.RoleGateFixer,
	}}
)

// The flags that several commands share.
var (
	// bodyFile has a board command read an entry's body from a file.
	bodyFile = Flag{Name: "body-file", Kind: Content}
	// whyFlag gives the reason for a call.
	whyFlag = Flag{Name: "why", Kind: Text}
	// reportFlags are those of the commands that report an issue of lym.
	reportFlags = []Flag{
		{Name: "body", Short: "b", Kind: TextOrInput},
		bodyFile,
		{Name: "label", Kind: Text},
		{Name: "attach", Kind: Text, Access: Barred, Instead: "put the text of the file in the report's body"},
	}
	// runStatusFlags, runPauseFlags and runGotoFlags are those of the commands over a run of either engine.
	runStatusFlags = []Flag{{Name: "interval", Kind: Word}, {Name: "json", Kind: Switch}, {Name: "watch", Kind: Switch}}
	runPauseFlags  = []Flag{{Name: "after", Kind: Word}, {Name: "before", Kind: Word}, {Name: "by", Kind: Text}, {Name: "clear", Kind: Switch}}
	runGotoFlags   = []Flag{{Name: "to", Kind: Word}, whyFlag, internalFlag("by", Text)}
)

// internalFlag returns the flag name of the given kind, which only lym's own calls of the command give.
func internalFlag(name string, kind Kind) Flag {
	return Flag{Name: name, Kind: kind, Access: Barred, Instead: "leave it out, since only lym itself gives it"}
}

// table is the list.
var table = slices.Concat(agentRows, orchRows)

// agentRows are the commands of the agents of a run and of the helpers, some of which an orch uses too.
var agentRows = []Row{
	{Command: "shuttle hook-web", roles: everyAgent, Argument: Word, ReadsInput: true},
	{Command: "loom output-paths", roles: everyAgent},
	{Command: "shuttle await-forks", roles: runAgents, Flags: []Flag{{Name: "cap", Kind: Word}}},

	{Command: "gate test", roles: builders, Argument: OwnPath, RunsCode: true, Flags: []Flag{
		{Name: "all", Kind: Switch}, {Name: "base", Kind: Word}, {Name: "card", Kind: Word}, {Name: "copies", Kind: Word},
		{Name: "diff", Kind: Switch}, {Name: "dir", Short: "C", Kind: OwnPath}, {Name: "gate", Kind: Word},
		{Name: "guards", Kind: Switch}, {Name: "guards-only", Kind: Switch}, {Name: "host", Kind: Word}, {Name: "main-packages", Kind: Switch},
		{Name: "no-carry", Kind: Switch}, {Name: "restart", Kind: Switch}, {Name: "stop-on-fail", Kind: Switch},
		{Name: "tags", Kind: Word}, {Name: "tier", Kind: Word}, {Name: "tier0-base", Kind: Word},
		{Name: "upto", Kind: Word}, {Name: "wait", Kind: Switch},
	}},
	{Command: "gate card-verify", roles: builders, Argument: Word, RunsCode: true, Flags: []Flag{{Name: "restart", Kind: Switch}}},
	{Command: "gate red-first", roles: builders, RunsCode: true, Flags: []Flag{{Name: "base", Kind: Word}, {Name: "gate", Kind: Word}}},
	{Command: "gate baseline raise", roles: builders, Argument: Word, Flags: []Flag{{Name: "reason", Kind: Text}}},
	{Command: "gate status", roles: everyAgent},
	{Command: "gate tests-judged", roles: everyAgent},
	{Command: "drift check", roles: builders, RunsCode: true},
	{Command: "rewrite check", roles: sampler, Argument: Word, RunsCode: true},
	{Command: "rewrite divide", roles: sampler, Argument: Word, Flags: []Flag{
		{Name: "exclude", Kind: Word}, {Name: "include", Kind: Word}, {Name: "model", Kind: Word}, {Name: "rate", Kind: Word}, {Name: "target", Kind: Word},
	}},

	{Command: "board upsert", roles: everyAgent, Argument: Entry, Flags: []Flag{
		bodyFile,
		{Name: "record-file", Kind: Content, Access: OrchOnly, Instead: "ask your parent to store the decision record, since only an orch or the operator does"},
	}},
	{Command: "board upsert-batch", roles: everyAgent, Argument: Entries},
	{Command: "board set-status", roles: everyAgent, Argument: Entry},
	{Command: "board set-deps", roles: everyAgent, Argument: Entry},
	{Command: "board merge", roles: keepers, Argument: Text, Flags: []Flag{bodyFile}},
	{Command: "board answer-goal", roles: roleRule{anyAgent: true, inRun: true, but: runAgents.but, named: orch.named}, Argument: Text},
	{Command: "board intake import", roles: intake, Argument: Text},
	{Command: "board intake close", roles: intakeAlone, Argument: Text},
	{Command: "board intake list", roles: intakeAlone, Flags: []Flag{{Name: "full", Kind: Switch}}},

	{Command: "loom validate-plan", roles: runAgents, RunsCode: true, Flags: []Flag{
		{Name: "lens-review", Kind: Switch}, {Name: "overlay", Kind: InputSwitch}, {Name: "part", Kind: Word}, {Name: "require-approved", Kind: Switch},
	}},
	{Command: "loom lint-go", roles: runAgents, RunsCode: true, Flags: []Flag{{Name: "base", Kind: Word}}},
	{Command: "loom join-parts", roles: roleRule{named: []string{loomengine.PartsPlanRole}}, RunsCode: true},
	{Command: "loom insert-card", roles: planWriters, Argument: Word, Flags: []Flag{{Name: "intent", Kind: Text}}},
	{Command: "loom remove-card", roles: planWriters, Argument: Word},
	{Command: "loom restore-renumber", roles: planWriters},
	{Command: "loom parent-review await", roles: runAgents, Argument: OwnSlug},
	{Command: "loom goal-approve", roles: roleRule{named: []string{loomengine.GoalApprovalRole}}},
	{Command: "loom raddle-propose", roles: raddle},
	{Command: "loom raddle-approve", roles: raddle},
	{Command: "loom pr-comments", roles: roleRule{anyAgent: true, inRun: true, but: runAgents.but, named: orch.named}},
	{Command: "loom pr-continue", roles: roleRule{named: []string{string(agentconfig.RolePRReviewer), agentname.RoleOrch}}},
	{Command: "loom decision add", roles: roleRule{named: []string{loomengine.ArbiterRole, samplerengine.Role, agentname.RoleAnswerer, agentname.RoleOrch}}, Argument: OwnSlug, Flags: []Flag{
		{Name: "amends-plan", Kind: Switch}, {Name: "by", Kind: Word}, {Name: "decision", Kind: Text}, {Name: "drops-create", Kind: Text},
		{Name: "from", Kind: Content, Access: OrchOnly, Instead: "record one decision per call with --title, --decision and --rationale"},
		{Name: "pattern-action", Kind: Word}, {Name: "pattern-entry", Kind: Word},
		{Name: "pattern-new", Kind: Text}, {Name: "pattern-old", Kind: Text}, {Name: "pattern-text", Kind: Text},
		{Name: "rationale", Kind: Text}, {Name: "title", Kind: Text},
	}},
	{Command: "loom circling accept", roles: arbiter, Argument: OwnSlug, Flags: []Flag{whyFlag}},
	{Command: "loom circling continue", roles: arbiter, Argument: OwnSlug, Flags: []Flag{{Name: "extra-round", Kind: Switch}, {Name: "in-scope", Kind: Word}, whyFlag}},

	{Command: "loom sampler-done", roles: sampler},

	{Command: "report cost", roles: costReaders, Flags: []Flag{{Name: "by", Kind: Word}, {Name: "format", Kind: Word}, {Name: "since", Kind: Word}}},
	{Command: "report timing", roles: costReaders, Flags: []Flag{{Name: "by", Kind: Word}, {Name: "format", Kind: Word}, {Name: "since", Kind: Word}}},
	{Command: "report stretch", roles: roleRule{named: []string{string(agentconfig.RoleDarn), agentname.RoleOrch}}, Flags: []Flag{
		{Name: "format", Kind: Word}, {Name: "since", Kind: Word}, {Name: "until", Kind: Word},
	}},

	{Command: "fabric merge-in", roles: sampler, Argument: Word},
	{Command: "fabric merge", roles: sampler, Flags: []Flag{{Name: "abort", Kind: Switch}, {Name: "continue", Kind: Switch}}},
	{Command: "fabric merge-stage", roles: sampler, Argument: OwnPath},

	{Command: "selfreport propose", roles: everyAgent, Argument: Text, Flags: reportFlags},
	{Command: "selfreport create", roles: everyAgent, Argument: Text, Flags: reportFlags},
}

// orchRows are the commands of an orch alone.
var orchRows = []Row{
	{Command: "orch refresh", roles: orch},
	{Command: "orch distill", roles: orch},
	{Command: "orch withdraw", roles: orch},
	{Command: "orch status", roles: orch},
	{Command: "orch resume-context", roles: orch},
	{Command: "orch rules", roles: orch, Flags: []Flag{{Name: "from", Kind: Content}}},
	{Command: "orch rc-on", roles: orch, Flags: []Flag{
		{Name: "strand", Kind: Word}, {Name: "timeout", Kind: Word},
		internalFlag("client", Text), internalFlag("socket", Text), internalFlag("tmux", Text),
	}},
	{Command: "slack hook", roles: orch, Argument: Word, ReadsInput: true},
	{Command: "slack start", roles: orch},

	{Command: "board promote", roles: orch, Argument: Text, Flags: []Flag{{Name: "account", Kind: Word}, {Name: "recipe", Kind: Word}}},
	{Command: "board queue", roles: orch, Argument: Text},
	{Command: "board remove", roles: orch, Argument: Text},
	{Command: "board rename", roles: orch, Argument: Text},
	{Command: "board accept-check", roles: orch, Argument: Text},
	{Command: "board intake start", roles: orch, Argument: Text},
	{Command: "board triage start", roles: orch, Argument: Text},

	{Command: "beam create", roles: orch, Argument: Word, Flags: []Flag{{Name: "anchor", Kind: Word}}},
	{Command: "beam describe", roles: orch, Argument: Word, Flags: []Flag{{Name: "draft", Kind: Switch}}},
	{Command: "beam land", roles: orch, Argument: Word},
	{Command: "beam merge-parent", roles: orch, Argument: Word},
	{Command: "beam pr open", roles: orch, Argument: Word},
	{Command: "beam pr status", roles: orch, Argument: Word},
	{Command: "beam pr update", roles: orch, Argument: Word},
	{Command: "beam pr close", roles: orch, Argument: Word},
	{Command: "beam ready", roles: orch, Argument: Word},
	{Command: "beam start", roles: orch, Argument: Word, Flags: []Flag{{Name: "all", Kind: Switch}, internalFlag("no-prime-claim", Switch)}},
	{Command: "beam start-goal", roles: orch, Argument: Word, Flags: []Flag{{Name: "anchor", Kind: Word}}},
	{Command: "beam stop", roles: orch, Argument: Word, Flags: []Flag{{Name: "all", Kind: Switch}, internalFlag("detached", Switch)}},
	{Command: "beam status", roles: orch, Flags: []Flag{{Name: "build-listing", Kind: Switch}}},
	{Command: "beam chase-wait", roles: orch, Argument: Word, Flags: []Flag{{Name: "until", Kind: Word}}},

	{Command: "batten run", roles: orch, Argument: Word, Flags: []Flag{
		{Name: "driver", Kind: Word},
		internalFlag("continue-pass", Switch), internalFlag("no-reopen", Switch), internalFlag("resume-parked", Switch),
	}},
	{Command: "batten status", roles: orch, Argument: Word, Flags: runStatusFlags},
	{Command: "batten pause", roles: orch, Argument: Word, Flags: runPauseFlags},
	{Command: "batten goto", roles: orch, Argument: Word, Flags: runGotoFlags},
	{Command: "batten cancel", roles: orch, Argument: Word, Flags: []Flag{{Name: "remove", Kind: Switch}, whyFlag}},
	{Command: "batten lock list", roles: orch},
	{Command: "batten lock release", roles: orch, Argument: Word, Flags: []Flag{{Name: "all", Kind: Switch}}},

	{Command: "loom start", roles: orch, Flags: []Flag{{Name: "no-wait", Kind: Switch}, {Name: "parent", Kind: Word}, internalFlag("resume-parked", Switch)}},
	{Command: "loom resume", roles: orch, Flags: []Flag{{Name: "no-wait", Kind: Switch}, whyFlag}},
	{Command: "loom status", roles: orch, Argument: Word, Flags: runStatusFlags},
	{Command: "loom pause", roles: orch, Argument: Word, Flags: runPauseFlags},
	{Command: "loom goto", roles: orch, Argument: Word, Flags: runGotoFlags},
	{Command: "loom decision store", roles: orch, Argument: Word},
	{Command: "loom decision replace", roles: orch, Argument: Word, Flags: []Flag{
		{Name: "base-sha256", Kind: Word}, {Name: "by", Kind: Word}, {Name: "from", Kind: Content}, {Name: "title", Kind: Text}, whyFlag,
	}},
	{Command: "loom decision rule", roles: orch, Argument: Word, Flags: []Flag{
		{Name: "by", Kind: Word}, {Name: "call", Kind: Text}, {Name: "finding", Kind: Text}, {Name: "follow-up", Kind: Text}, {Name: "no-change", Kind: Switch}, whyFlag,
	}},
	{Command: "loom parent-review answer", roles: orch, Argument: Word, Flags: []Flag{
		{Name: "ask", Kind: Word}, {Name: "findings-file", Kind: Content}, {Name: "satisfied", Kind: Switch},
	}},
	{Command: "drift amend", roles: orch, Argument: Word, Flags: []Flag{
		{Name: "accept", Kind: Word}, {Name: "discard", Kind: Switch}, {Name: "entries", Kind: Content}, {Name: "reject", Kind: Text}, {Name: "restore", Kind: Switch},
	}},
	{Command: "drift defer", roles: orch, Argument: Word},

	{Command: "tender pause", roles: orch, Argument: Word, Flags: []Flag{
		{Name: "grace", Kind: Word}, {Name: "hold", Kind: Text}, {Name: "until", Kind: Word}, {Name: "until-landed", Kind: Word}, {Name: "until-step", Kind: Text}, whyFlag,
	}},
	{Command: "tender resume", roles: orch, Argument: Word, Flags: []Flag{whyFlag}},
	{Command: "tender revive", roles: orch, Argument: Word},
	{Command: "tender status", roles: orch},
	{Command: "fabric add", roles: orch, Argument: Word, Flags: []Flag{
		{Name: "adopt-local", Kind: Switch, Access: Barred, Instead: "leave it out, since an orch never adopts a local branch"},
		{Name: "parent", Kind: Word},
	}},
	{Command: "reed list", roles: orch},
	{Command: "adopt", roles: orch, Argument: Word, Flags: []Flag{
		{Name: "all", Kind: Switch}, {Name: "archives", Kind: Switch}, {Name: "here", Kind: Switch}, {Name: "no-orch", Kind: Switch},
		{Name: "take-hold", Kind: Switch, Access: Barred, Instead: "ask the operator, who alone moves another machine's hold here"},
	}},
	{Command: "rewrite new", roles: orch, Flags: []Flag{{Name: "slug", Kind: Word}}},
	{Command: "action stop", roles: orch, Argument: Word},
	{Command: "hibernate request", roles: orch, Flags: []Flag{{Name: "after", Kind: Word}, {Name: "after-all", Kind: Switch}, {Name: "resume-on-wake", Kind: Switch}}},
	{Command: "hibernate cancel", roles: orch},
	{Command: "hibernate status", roles: orch},
}

// rootFlags are the flags every command takes.
var rootFlags = []Flag{{Name: "verbose", Short: "v", Kind: Count}, {Name: "envelope", Kind: Switch}}

// Rows returns the list.
func Rows() []Row {
	return slices.Clone(table)
}

// admits reports whether the role of name may use a command with this rule.
func (r roleRule) admits(name agentname.Name) bool {
	if hasRole(name, r.named) {
		return true
	}
	return r.anyAgent && (!r.inRun || name.Slug != "") && !hasRole(name, r.but)
}

// hasRole reports whether name has one of roles, a numbered form included.
func hasRole(name agentname.Name, roles []string) bool {
	return slices.ContainsFunc(roles, func(role string) bool { return agentname.MatchesRole(name.Role, role) })
}
