// contract.go states a Landlock ruleset as a plain contract:
// the paths a process inside the area may read, execute and write, and what it reaches outside the area.

package areaengine

// What a process inside reaches outside the area that no path rule decides, as the contract states it.
const (
	// networkReach is the area's network.
	// The ruleset handles no Landlock network right, and the seccomp filter adds no connect rule.
	networkReach = "open: the area handles no network right, so a process inside reaches every host and port the machine reaches"
	// scopedReach is what the ruleset's two scopes keep inside the area.
	scopedReach = "only to processes of its own domain or one nested below it: " +
		"a process inside signals no process outside and connects to no abstract unix socket outside"
)

// hostExits are the supervisor verbs a process inside may ask.
// Each carries what the supervisor does for it outside the area.
// The attach-scope verb is not one: it refuses every caller with a seccomp filter, and every process inside carries one.
var hostExits = []HostExit{
	{VerbBoot, "starts the area's tmux server when none answers, and the session of a worktree directly under the hub root"},
	{VerbCapMemory, "moves a process of the area into a new pane or run scope that caps its memory"},
	{VerbKillScope, "kills every process of a pane or run scope the supervisor made"},
	{VerbSlackRelay, "starts, stops or reports the hub's Slack relay, which runs outside the area, and sets the machine's presence"},
	{VerbWindow, "opens a host terminal window attached to the session of a worktree directly under the hub root"},
	{VerbHibernate, "hibernates the machine"},
	{VerbDeploy, "records a landed commit as the pending deploy, which only the operator runs from a host shell"},
	{VerbRules, "answers the area's ruleset"},
	{VerbBeamStart, "starts `lym beam start` inside the area in a worktree directly under the hub root, and answers its pid at once"},
}

// Contract is a ruleset stated as what a process restricted by it may do, for a reader who knows no Landlock.
type Contract struct {
	// Inside lists the paths the process may touch.
	Inside InsideContract `json:"inside"`
	// Outside lists what the process reaches beyond those paths.
	Outside OutsideContract `json:"outside"`
}

// InsideContract lists each path a ruleset grants once, under the widest of read, execute and write it allows.
// A path no list names, and nothing under it, is neither read nor written.
type InsideContract struct {
	// Read lists the paths the process may read, and list when a path is a directory, and nothing more.
	Read []string `json:"read"`
	// Execute lists the paths the process may read and execute, and not write.
	Execute []string `json:"execute"`
	// Write lists the paths the process may write to.
	Write []string `json:"write"`
	// Sockets lists the directories the process may create its own sockets in and remove files from, writing nothing else.
	Sockets []string `json:"sockets"`
}

// OutsideContract lists what a process inside reaches outside the area.
type OutsideContract struct {
	// HostExits are the requests the area's supervisor carries out on the host, the one way a process inside acts there.
	HostExits []HostExit `json:"host_exits"`
	// Connect lists the unix sockets, and the directories of unix sockets, the process may connect to.
	Connect []string `json:"connect"`
	// Network states the process's reach over the network.
	Network string `json:"network"`
	// Signals states which processes the process may signal, or reach through an abstract unix socket.
	Signals string `json:"signals"`
}

// HostExit is one request a process inside may make of the area's supervisor.
// None takes a command line from the area.
type HostExit struct {
	// Verb is the request's name on the supervisor's socket.
	Verb Verb `json:"verb"`
	// Does says what the supervisor does for it.
	Does string `json:"does"`
}

// ContractOf answers the contract of the Landlock rules rules, which keeps their order.
// A rule that grants write lands in Write, else one that grants execute in Execute, else one that grants read in Read.
// A rule that grants only making sockets lands in Sockets, and one that grants connecting lands in Connect as well.
// The host exits, the network and the signals are the same for every ruleset an area applies.
func ContractOf(rules []Rule) Contract {
	contract := Contract{
		Inside: InsideContract{Read: []string{}, Execute: []string{}, Write: []string{}, Sockets: []string{}},
		Outside: OutsideContract{
			HostExits: append([]HostExit(nil), hostExits...),
			Connect:   []string{},
			Network:   networkReach,
			Signals:   scopedReach,
		},
	}
	inside := &contract.Inside
	for _, rule := range rules {
		switch {
		case rule.Access&accessWriteFile != 0:
			inside.Write = append(inside.Write, rule.Path)
		case rule.Access&accessExecute != 0:
			inside.Execute = append(inside.Execute, rule.Path)
		case rule.Access&accessRead != 0:
			inside.Read = append(inside.Read, rule.Path)
		case rule.Access&accessMakeSocket != 0:
			inside.Sockets = append(inside.Sockets, rule.Path)
		}
		if rule.Access&AccessResolveUnix != 0 {
			contract.Outside.Connect = append(contract.Outside.Connect, rule.Path)
		}
	}
	return contract
}
