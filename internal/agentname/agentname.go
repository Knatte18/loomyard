// Package agentname is the sole former, parser and validator of agent names.
//
// A full name has the form "<shortname>:<role>" in the prime and in a standalone run.
// In a task worktree it has the form "<shortname>:<slug>:<role>".
// The shortname is 2-6 characters of [a-z][a-z0-9];
// the slug and the role are [a-z][a-z0-9-]*.
// Form, parse, validate and match names through this package only.
// This package imports the standard library only.
//
// # Where names are formed
//
// A program sender is "<shortname>:<NAME>", with an upper-case NAME matching [A-Z][A-Z0-9_]*.
// FormatProgram forms it and ParseProgram parses it.
// A program acting for one beam signs "<shortname>:<slug>:<NAME>".
// FormatScopedProgram forms it, and ParseProgram reads it as the same (shortname, name) pair.
// EXTERNAL is the reserved name of a sender that cannot be placed.
// A strand's full name is formed once and stored in the strand record;
// that stored name is the only key that delivery and lookup resolve through.
// Pane titles and Claude session names are display mirrors.
// A full name never names a tmux session or socket, since tmux rewrites ':' and '.' there.
// A per-strand file, such as a mail flag, is named by FileName.
// A name shown across machines takes the machine's name in front, as "<machine>::<name>".
// FormatMachineAddress forms it.
// ParseMachineAddress parses it and IsMachineAddress tells it apart.
//
// The module that spawns an agent owns its role name as a constant declared in that module.
// It is never an inline literal in the spawn spec.
// There is no shared list of roles, and the role set stays open.
// A seat table's role is its prefix, declared in the spawning module.
// Its lead's role is the prefix alone.
// A later seat's role suffix may come from the recipe or config.
// The role grammar and the table's uniqueness check bound it.
//
// A run's parent is the worktree its pair was created from, recorded once in the origin record.
// Its agent name is resolved at use as the orch role's name in that worktree.
// It is never stored in a seed or read from the caller's environment.
// The hub's shortname is recorded in .lym-shortname at the board root.
package agentname

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	// RoleOrch is the role other processes address the orchestrator strand by.
	RoleOrch = "orch"
	// RoleDriver is the role of a driver strand that an earlier lym left.
	RoleDriver = "driver"
	// RoleArbiter is the role of a run's arbiter strand, which takes calls on the run's content and scope.
	RoleArbiter = "arbiter"
	// RoleTackler is the role of a tackler strand, which repairs a stopped step inside a run's drive.
	RoleTackler = "tackler"
	// RolePiecer is the role of a piecer strand, which settles an operational stop from outside a run's drive.
	RolePiecer = "piecer"
	// RoleTriage is the role of a triage strand, which bundles a dobby's listed notes into tasks.
	RoleTriage = "triage"
	// RoleBoardTidy is the role of a board-tidy strand, which tidies the board's notes and waits.
	RoleBoardTidy = "board-tidy"
	// RoleAnswerer is the role of an answerer strand, which answers a run agent's question within the run's records.
	RoleAnswerer = "answerer"
	// RoleRaddle is the role of a raddle agent's strand, which proposes how a Sketch splits into board entries.
	RoleRaddle = "raddle"

	// CallerOperator is the caller label of a process with no strand, the operator at a terminal.
	CallerOperator = "operator"

	// ProgramRelay is the program name of a dobby's run relay.
	ProgramRelay = "RELAY"
	// ProgramAutonomy is the program name of a dobby's autonomy module.
	ProgramAutonomy = "AUTONOMY"

	// StrandNameEnv is the env key that holds a strand's full name.
	StrandNameEnv = "LYM_STRAND_NAME"
	// ParentEnv is the env key that holds the full name of the session that spawned the worktree's run.
	ParentEnv = "LYM_PARENT"
	// LymBinEnv is the env key that holds the absolute path of the lym binary, not its directory.
	LymBinEnv = "LYM_BIN"
	// TentEnv is the env key that, with any value but an empty one, says the process runs inside a tent.
	// Whoever starts the process there sets it.
	// The process can set or clear it itself, so it may only take a right away and never give one.
	TentEnv = "LYM_TENT"
	// DoorEnv is the env key of a process that runs outside a tent for an agent inside one.
	// Its value is the path of that agent's code worktree, or for an orch that of its hub with a separator at the end.
	// Any value but an empty one marks the process.
	// What the process starts inherits the key, and it may only take a right away and never give one.
	DoorEnv = "LYM_TENT_DOOR"

	sep = ":"
)

// Name is a parsed agent name.
// Slug is empty in the prime and in a standalone run.
type Name struct {
	Shortname string
	Slug      string
	Role      string
}

// String joins the segments with ":", omitting an empty slug.
func (n Name) String() string {
	if n.Slug == "" {
		return n.Shortname + sep + n.Role
	}
	return n.Shortname + sep + n.Slug + sep + n.Role
}

// isLower reports whether c is a lower-case ASCII letter.
func isLower(c byte) bool { return c >= 'a' && c <= 'z' }

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// ValidateShortname checks the repo shortname grammar [a-z][a-z0-9]{1,5}.
func ValidateShortname(shortname string) error {
	ok := len(shortname) >= 2 && len(shortname) <= 6 && isLower(shortname[0])
	for i := 1; ok && i < len(shortname); i++ {
		ok = isLower(shortname[i]) || isDigit(shortname[i])
	}
	if !ok {
		return fmt.Errorf("agent name shortname %q is invalid: must match [a-z][a-z0-9]{1,5} (2-6 characters, no '-', ':', '.' or '@')", shortname)
	}
	return nil
}

// SlugGrammar is the slug grammar, which is the role grammar too, as a pattern a message can print.
const SlugGrammar = "[a-z][a-z0-9-]*"

// validateDashed checks the slug and role grammar SlugGrammar;
// kind says which of the two v is, "slug" or "role".
func validateDashed(kind, v string) error {
	ok := v != "" && isLower(v[0])
	for i := 1; ok && i < len(v); i++ {
		ok = isLower(v[i]) || isDigit(v[i]) || v[i] == '-'
	}
	if !ok {
		return fmt.Errorf("agent name %s %q is invalid: must match %s", kind, v, SlugGrammar)
	}
	return nil
}

// ValidateSlug checks the task worktree slug grammar [a-z][a-z0-9-]*.
func ValidateSlug(slug string) error { return validateDashed("slug", slug) }

// ValidateRole checks the role grammar [a-z][a-z0-9-]*;
// the set of roles is open.
func ValidateRole(role string) error { return validateDashed("role", role) }

// RoleRule states the role grammar in words, for a message that asks a person for a role or refuses one.
const RoleRule = "lowercase letters, digits and dashes, starting with a letter"

// SlugRule states the slug grammar in words, for a message that refuses a slug.
const SlugRule = RoleRule

// RoleFromText turns a role a person typed into the role grammar's shape where the text allows it:
// it lowercases the text and joins its words with a dash, so "My Agent" becomes "my-agent".
// Text holding a character the grammar refuses keeps it, so the result still needs ValidateRole.
func RoleFromText(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), "-"))
}

// Format returns the full name of the validated segments;
// an empty slug gives the two-segment form.
func Format(shortname, slug, role string) (string, error) {
	if err := ValidateShortname(shortname); err != nil {
		return "", err
	}
	if slug != "" {
		if err := ValidateSlug(slug); err != nil {
			return "", err
		}
	}
	if err := ValidateRole(role); err != nil {
		return "", err
	}
	return Name{Shortname: shortname, Slug: slug, Role: role}.String(), nil
}

// Parse accepts exactly two segments (prime) or three (task).
func Parse(name string) (Name, error) {
	parts := strings.Split(name, sep)
	var n Name
	switch len(parts) {
	case 2:
		n = Name{Shortname: parts[0], Role: parts[1]}
	case 3:
		n = Name{Shortname: parts[0], Slug: parts[1], Role: parts[2]}
	default:
		return Name{}, fmt.Errorf("agent name %q is invalid: want <shortname>:<role> or <shortname>:<slug>:<role>", name)
	}
	if _, err := Format(n.Shortname, n.Slug, n.Role); err != nil {
		return Name{}, fmt.Errorf("agent name %q: %w", name, err)
	}
	if len(parts) == 3 && n.Slug == "" {
		return Name{}, fmt.Errorf("agent name %q is invalid: empty slug segment", name)
	}
	return n, nil
}

// External is the reserved program-sender name of a sender that cannot be placed.
const External = "EXTERNAL"

// isUpper reports whether c is an upper-case ASCII letter.
func isUpper(c byte) bool { return c >= 'A' && c <= 'Z' }

// validateProgramName checks the program name grammar [A-Z][A-Z0-9_]*.
func validateProgramName(name string) error {
	ok := name != "" && isUpper(name[0])
	for i := 1; ok && i < len(name); i++ {
		ok = isUpper(name[i]) || isDigit(name[i]) || name[i] == '_'
	}
	if !ok {
		return fmt.Errorf("agent program name %q is invalid: must match [A-Z][A-Z0-9_]*", name)
	}
	return nil
}

// FormatProgram returns the validated shortname and upper-case program name as "<shortname>:<NAME>".
// The upper-case name tells a program sender, such as a batten row, from a strand role.
func FormatProgram(shortname, name string) (string, error) {
	if err := ValidateShortname(shortname); err != nil {
		return "", err
	}
	if err := validateProgramName(name); err != nil {
		return "", err
	}
	return shortname + sep + name, nil
}

// MachineAddressSeparator joins a machine's name to an agent's or program's name in the cross-machine address form.
const MachineAddressSeparator = "::"

// FormatMachineAddress returns name in the cross-machine address form "<machine>::<name>".
// The form tells a reader on another machine, or in Slack, which machine the agent or program lives on.
// It validates neither part: name is a full name this package already formed.
func FormatMachineAddress(machine, name string) string {
	return machine + MachineAddressSeparator + name
}

// MachineAddress is a parsed cross-machine address: the machine an agent lives on and the agent's name there.
type MachineAddress struct {
	Machine string
	Name    Name
}

// IsMachineAddress reports whether name holds MachineAddressSeparator.
// It is the routing test for a name that may live on another machine and judges nothing else.
func IsMachineAddress(name string) bool {
	return strings.Contains(name, MachineAddressSeparator)
}

// ParseMachineAddress parses "<machine>::<name>", where name is a strand's full name of any role.
// ownNames are this machine's current and former names.
// A post to this machine takes the bare name.
// checkMachine is the machine name rule, which judges the machine part.
func ParseMachineAddress(address string, ownNames []string, checkMachine func(string) error) (MachineAddress, error) {
	machine, namePart, found := strings.Cut(address, MachineAddressSeparator)
	if !found || machine == "" || namePart == "" {
		return MachineAddress{}, fmt.Errorf("agent address %q is invalid: want <machine>::<name>", address)
	}
	for _, own := range ownNames {
		if machine == own {
			return MachineAddress{}, fmt.Errorf("agent address %q names this machine (%s); way forward: name the agent without the machine, as %s",
				address, machine, namePart)
		}
	}
	if err := checkMachine(machine); err != nil {
		return MachineAddress{}, fmt.Errorf("agent address %q: %w", address, err)
	}
	name, err := Parse(namePart)
	if err != nil {
		return MachineAddress{}, fmt.Errorf("agent address %q: %w; way forward: name a strand of that machine, such as %s",
			address, err, FormatMachineAddress(machine, "<shortname>:orch"))
	}
	return MachineAddress{Machine: machine, Name: name}, nil
}

// FormatScopedProgram returns the validated shortname, slug and upper-case program name
// as "<shortname>:<slug>:<NAME>".
// An empty slug gives the two-segment form.
// A scoped sender is a program that acts for one beam, such as the beam's dobby.
func FormatScopedProgram(shortname, slug, name string) (string, error) {
	if slug == "" {
		return FormatProgram(shortname, name)
	}
	if err := ValidateShortname(shortname); err != nil {
		return "", err
	}
	if err := ValidateSlug(slug); err != nil {
		return "", err
	}
	if err := validateProgramName(name); err != nil {
		return "", err
	}
	return shortname + sep + slug + sep + name, nil
}

// ParseProgram accepts "<shortname>:<NAME>" or "<shortname>:<slug>:<NAME>".
// It returns the shortname and the upper-case program name.
func ParseProgram(full string) (shortname, name string, err error) {
	parts := strings.Split(full, sep)
	switch len(parts) {
	case 2:
		_, err = FormatProgram(parts[0], parts[1])
	case 3:
		if parts[1] == "" {
			err = fmt.Errorf("empty slug segment")
		} else {
			_, err = FormatScopedProgram(parts[0], parts[1], parts[2])
		}
	default:
		return "", "", fmt.Errorf("agent program name %q is invalid: want <shortname>:<NAME> or <shortname>:<slug>:<NAME>", full)
	}
	if err != nil {
		return "", "", fmt.Errorf("agent program name %q: %w", full, err)
	}
	return parts[0], parts[len(parts)-1], nil
}

// IsProgram reports whether full parses as a program sender, such as "<shortname>:EXTERNAL".
func IsProgram(full string) bool {
	_, _, err := ParseProgram(full)
	return err == nil
}

// TaskSlug returns the slug of a strand name that parses and carries one.
// It returns the empty string for a name with no slug and for a name that does not parse.
func TaskSlug(strandName string) string {
	name, err := Parse(strandName)
	if err != nil {
		return ""
	}
	return name.Slug
}

// NumberRole returns role when held does not contain it, else role-N for the lowest N >= 2 not held.
// held is the role segments of every strand in the worktree's state, live or dormant.
func NumberRole(role string, held []string) string {
	taken := make(map[string]bool, len(held))
	for _, h := range held {
		taken[h] = true
	}
	if !taken[role] {
		return role
	}
	for n := 2; ; n++ {
		if c := role + "-" + strconv.Itoa(n); !taken[c] {
			return c
		}
	}
}

// MatchesRole reports whether role is base itself or a numbered form of it: base-N with N >= 2.
func MatchesRole(role, base string) bool {
	if role == base {
		return true
	}
	suffix, ok := strings.CutPrefix(role, base+"-")
	if !ok {
		return false
	}
	n, err := strconv.Atoi(suffix)
	return err == nil && n >= 2 && strconv.Itoa(n) == suffix
}

// CallerLabel classifies a caller's full strand name into its label for the shed history.
// An empty strand reads as "operator";
// a strand whose role is "orch" or "driver", or a numbered form of either, reads as that role;
// any other strand reads as its own role.
// The label of a strand that does not parse is the text after its last ":", or the whole strand when it has none.
// The label is for reports only: never base a decision on it, since a caller may choose its own strand.
func CallerLabel(strand string) string {
	if strand == "" {
		return CallerOperator
	}
	role := strand[strings.LastIndex(strand, sep)+1:]
	if n, err := Parse(strand); err == nil {
		role = n.Role
	}
	for _, base := range []string{RoleOrch, RoleDriver} {
		if MatchesRole(role, base) {
			return base
		}
	}
	return role
}

// Resolve returns the name a --name-style query gives: a bare role segment is formed under (shortname, slug);
// a query containing ":" is read as a full name.
func Resolve(shortname, slug, query string) (Name, error) {
	if !strings.Contains(query, sep) {
		if _, err := Format(shortname, slug, query); err != nil {
			return Name{}, err
		}
		return Name{Shortname: shortname, Slug: slug, Role: query}, nil
	}
	n, err := Parse(query)
	if err != nil {
		return Name{}, err
	}
	if n.Shortname != shortname || n.Slug != slug {
		return Name{}, fmt.Errorf("agent name %q belongs to %q, not to %q; way forward: pass the role segment alone, or run the command from the worktree the full name belongs to",
			query, n.prefix(), Name{Shortname: shortname, Slug: slug}.prefix())
	}
	return n, nil
}

// prefix returns the name without its role segment.
func (n Name) prefix() string {
	if n.Slug == "" {
		return n.Shortname
	}
	return n.Shortname + sep + n.Slug
}

// Matches reports whether query addresses the strand named full.
// It matches when query equals full, or when query is a bare role segment equal to full's role.
// A full name that does not parse matches by equality only.
func Matches(full, query string) bool {
	if full == query {
		return true
	}
	if strings.Contains(query, sep) {
		return false
	}
	n, err := Parse(full)
	return err == nil && n.Role == query
}

// StandaloneShortname derives a standalone run's shortname: "s" plus the first five characters of hash8.
func StandaloneShortname(hash8 string) string {
	if len(hash8) > 5 {
		hash8 = hash8[:5]
	}
	return "s" + hash8
}

// fileNameSep is the character that stands in for ":" in a per-strand file name.
// No name segment holds ".", so the mapping is one to one.
const fileNameSep = "."

// FileName returns the file name a per-strand file of full takes: full with every ":" turned into ".".
// A full name is not a valid file name on Windows, where ":" is reserved.
func FileName(full string) string {
	return strings.ReplaceAll(full, sep, fileNameSep)
}
