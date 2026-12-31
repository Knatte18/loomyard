// table.go holds the closed list of the lym commands that may leave a tent, with the roles and the words of each.

package tentdoor

import (
	"slices"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/agentname"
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
	// OwnPath is a path, or a pattern of paths, in the caller's own worktrees.
	OwnPath
	// OwnSlug is the slug of the caller's own task.
	OwnSlug
	// Entry is a JSON object that names one board entry.
	Entry
	// Entries is a JSON object whose "tasks" each name a board entry.
	Entries
	// TextOrInput is a text, or "-" for the input.
	TextOrInput
	// Content is a file whose content goes out as the input, so that outside it is "-", or empty when the call named no file.
	Content
	// Refused is a flag of the command that no call out of a tent may give.
	Refused
)

// Flag is one flag of a command on the list.
type Flag struct {
	Name string
	// Short is the one-letter form, empty for none.
	Short string
	Kind  Kind
	// Instead is the way forward for a flag that is refused.
	Instead string
}

// roleRule says which roles may use a command.
type roleRule struct {
	// runAgents admits every agent of a task's run but an orch.
	runAgents bool
	// named admits these roles, numbered forms included.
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
	// RunsCode marks a command that builds or runs what an agent can write.
	RunsCode bool
	roles    roleRule
}

// boardKeepers are the roles whose work is the whole board.
var boardKeepers = []string{agentname.RoleTriage, agentname.RoleBoardTidy, intakeagent.Role}

var (
	everyAgent = roleRule{runAgents: true, named: boardKeepers}
	runAgents  = roleRule{runAgents: true}
	keepers    = roleRule{named: boardKeepers}
	arbiter    = roleRule{named: []string{loomengine.ArbiterRole}}
	sampler    = roleRule{named: []string{samplerengine.Role}}
)

// bodyFile is the flag that has a board command read an entry's body from a file.
var bodyFile = Flag{Name: "body-file", Kind: Content}

// reportFlags are the flags of the commands that report an issue of lym.
var reportFlags = []Flag{
	{Name: "body", Short: "b", Kind: TextOrInput},
	bodyFile,
	{Name: "label", Kind: Text},
	{Name: "attach", Kind: Refused, Instead: "put the text of the file in the report's body"},
}

// whyFlag gives the reason for a call.
var whyFlag = Flag{Name: "why", Kind: Text}

// table is the list.
var table = []Row{
	{Command: "shuttle hook-web", roles: everyAgent, Argument: Word, ReadsInput: true},
	{Command: "loom output-paths", roles: everyAgent},

	{Command: "gate test", roles: runAgents, Argument: OwnPath, RunsCode: true, Flags: []Flag{
		{Name: "all", Kind: Switch}, {Name: "base", Kind: Word}, {Name: "card", Kind: Word}, {Name: "copies", Kind: Word},
		{Name: "diff", Kind: Switch}, {Name: "dir", Short: "C", Kind: OwnPath}, {Name: "gate", Kind: Word},
		{Name: "guards", Kind: Switch}, {Name: "host", Kind: Word}, {Name: "main-packages", Kind: Switch},
		{Name: "no-carry", Kind: Switch}, {Name: "restart", Kind: Switch}, {Name: "stop-on-fail", Kind: Switch},
		{Name: "tags", Kind: Word}, {Name: "tier", Kind: Word}, {Name: "tier0-base", Kind: Word},
		{Name: "upto", Kind: Word}, {Name: "wait", Kind: Switch},
	}},
	{Command: "gate card-verify", roles: runAgents, Argument: Word, RunsCode: true, Flags: []Flag{{Name: "restart", Kind: Switch}}},
	{Command: "gate red-first", roles: runAgents, RunsCode: true, Flags: []Flag{{Name: "base", Kind: Word}, {Name: "gate", Kind: Word}}},
	{Command: "gate baseline raise", roles: runAgents, Argument: Word, Flags: []Flag{{Name: "reason", Kind: Text}}},
	{Command: "gate status", roles: everyAgent},
	{Command: "drift check", roles: runAgents, RunsCode: true},
	{Command: "rewrite check", roles: sampler, Argument: Word, RunsCode: true},

	{Command: "board upsert", roles: everyAgent, Argument: Entry, Flags: []Flag{
		bodyFile,
		{Name: "record-file", Kind: Refused, Instead: "ask your parent to store the decision record, since only a session outside a tent does"},
	}},
	{Command: "board upsert-batch", roles: everyAgent, Argument: Entries},
	{Command: "board set-status", roles: everyAgent, Argument: Entry},
	{Command: "board set-deps", roles: everyAgent, Argument: Entry},
	{Command: "board merge", roles: keepers, Argument: Text, Flags: []Flag{bodyFile}},
	{Command: "board answer-goal", roles: runAgents, Argument: Text},
	{Command: "board intake import", roles: roleRule{named: []string{intakeagent.Role}}, Argument: Text},
	{Command: "board intake close", roles: roleRule{named: []string{intakeagent.Role}}, Argument: Text},
	{Command: "board intake list", roles: roleRule{named: []string{intakeagent.Role}}, Flags: []Flag{{Name: "full", Kind: Switch}}},

	{Command: "loom validate-plan", roles: runAgents, RunsCode: true, Flags: []Flag{
		{Name: "lens-review", Kind: Switch}, {Name: "overlay", Kind: InputSwitch}, {Name: "part", Kind: Word}, {Name: "require-approved", Kind: Switch},
	}},
	{Command: "loom join-parts", roles: roleRule{named: []string{loomengine.PartsPlanRole}}, RunsCode: true},
	{Command: "loom goal-approve", roles: roleRule{named: []string{loomengine.GoalApprovalRole}}},
	{Command: "loom pr-comments", roles: runAgents},
	{Command: "loom pr-continue", roles: roleRule{named: []string{string(agentconfig.RolePRReviewer)}}},
	{Command: "loom decision add", roles: roleRule{named: []string{loomengine.ArbiterRole, samplerengine.Role, agentname.RoleAnswerer}}, Argument: OwnSlug, Flags: []Flag{
		{Name: "amends-plan", Kind: Switch}, {Name: "by", Kind: Word}, {Name: "decision", Kind: Text}, {Name: "drops-create", Kind: Text},
		{Name: "from", Kind: Refused, Instead: "record one decision per call with --title, --decision and --rationale"},
		{Name: "pattern-action", Kind: Word}, {Name: "pattern-entry", Kind: Word}, {Name: "pattern-text", Kind: Text},
		{Name: "rationale", Kind: Text}, {Name: "title", Kind: Text},
	}},
	{Command: "loom circling accept", roles: arbiter, Argument: OwnSlug, Flags: []Flag{whyFlag}},
	{Command: "loom circling continue", roles: arbiter, Argument: OwnSlug, Flags: []Flag{{Name: "extra-round", Kind: Switch}, {Name: "in-scope", Kind: Word}, whyFlag}},

	{Command: "loom sampler-done", roles: sampler},

	{Command: "fabric merge-in", roles: sampler, Argument: Word},
	{Command: "fabric merge", roles: sampler, Flags: []Flag{{Name: "abort", Kind: Switch}, {Name: "continue", Kind: Switch}}},
	{Command: "fabric merge-stage", roles: sampler, Argument: OwnPath},

	{Command: "selfreport propose", roles: everyAgent, Argument: Text, Flags: reportFlags},
	{Command: "selfreport create", roles: everyAgent, Argument: Text, Flags: reportFlags},
}

// rootFlags are the flags every command takes.
var rootFlags = []Flag{{Name: "verbose", Short: "v", Kind: Count}, {Name: "envelope", Kind: Switch}}

// Rows returns the list.
func Rows() []Row {
	return slices.Clone(table)
}

// admits reports whether the role of name may use a command with this rule.
func (r roleRule) admits(name agentname.Name) bool {
	if r.runAgents && name.Slug != "" && !agentname.MatchesRole(name.Role, agentname.RoleOrch) {
		return true
	}
	return hasRole(name, r.named)
}

// hasRole reports whether name has one of roles, a numbered form included.
func hasRole(name agentname.Name, roles []string) bool {
	return slices.ContainsFunc(roles, func(role string) bool { return agentname.MatchesRole(name.Role, role) })
}
