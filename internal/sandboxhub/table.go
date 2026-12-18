// table.go holds the closed table of lym verbs a run session drives on a sandbox hub and the flags each row admits.
// It marks the rows an orch of the owning hub may send, and renders the help text from the table.

package sandboxhub

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// Place says where a row runs.
type Place int

const (
	// PlacePrime runs the row's verb in the sandbox's prime worktree.
	PlacePrime Place = iota
	// PlaceTaskWorktree runs the row's verb in the task worktree the request's slug names.
	PlaceTaskWorktree
	// PlaceInProcess answers the row on the host itself, with no child process.
	PlaceInProcess
)

// FlagKind says what values a declared flag takes.
type FlagKind int

const (
	// FlagSwitch is a boolean flag, given at most once, whose value is true or false.
	FlagSwitch FlagKind = iota
	// FlagSingle takes one value and is given at most once.
	FlagSingle
	// FlagRepeated takes one value each time it is given, and may be given more than once.
	FlagRepeated
)

// Need says whether a row takes a slug or a payload.
type Need int

const (
	// NeedNone takes none.
	NeedNone Need = iota
	// NeedOptional takes one or none.
	NeedOptional
	// NeedRequired takes exactly one.
	NeedRequired
)

// FlagSpec is one flag a row admits, by its long name.
type FlagSpec struct {
	Name string
	Kind FlagKind
}

// Row is one entry of the table: a lym verb path and what a request of it may carry.
// The config verb has two rows, its read row and its write row.
// A request takes the write row when it sets or unsets a key.
type Row struct {
	// ID is the row's verb path, such as "board get", which the child runs.
	ID string
	// Place is where the row runs.
	Place Place
	// Writes marks a row that changes the sandbox.
	Writes bool
	// Slug is whether the row takes the slug of a task worktree.
	Slug Need
	// SlugIsArgument marks a row whose verb takes the slug as its positional;
	// any other row's slug only selects the worktree the child runs in.
	SlugIsArgument bool
	// Payload is whether the row takes its one positional payload; the records row's payload is the path it prints.
	Payload Need
	// PayloadLabel names the payload in the help text.
	PayloadLabel string
	// Flags are the flags the row admits; every other flag is refused.
	Flags []FlagSpec
	// OrchSends marks a row that an orch of the owning hub, numbered or not, may send as well as its run sessions.
	OrchSends bool
}

// Row ids the judge treats apart, and the flags it reads, by their long names.
const (
	configRowID  = "config"
	recordsRowID = "records"

	flagPrint    = "print"
	flagResolved = "resolved"
	flagSet      = "set"
	flagUnset    = "unset"
	flagLayer    = "layer"
	flagWhy      = "why"
)

// Flags several rows share.
var whyFlag = FlagSpec{Name: flagWhy, Kind: FlagSingle}

// boardPayloadLabel names the JSON payload of a board verb in the help text.
const boardPayloadLabel = "<json>"

// table is the closed set of rows, reads first.
var table = []Row{
	{ID: "board get", Place: PlacePrime, Payload: NeedRequired, PayloadLabel: boardPayloadLabel},
	{ID: "board list", Place: PlacePrime},
	{ID: "board find", Place: PlacePrime, Payload: NeedRequired, PayloadLabel: "<text>"},
	{ID: "board labels", Place: PlacePrime},
	{ID: "board profiles", Place: PlacePrime},
	{ID: configRowID, Place: PlacePrime, Payload: NeedRequired, PayloadLabel: "<module>",
		Flags: []FlagSpec{{Name: flagPrint, Kind: FlagSwitch}, {Name: flagResolved, Kind: FlagSwitch}, {Name: flagLayer, Kind: FlagSingle}}},
	{ID: "tender status", Place: PlacePrime},
	{ID: "beam status", Place: PlacePrime},
	{ID: "loom status", Place: PlaceTaskWorktree, Slug: NeedRequired},
	{ID: "drift status", Place: PlaceTaskWorktree, Slug: NeedRequired},
	{ID: recordsRowID, Place: PlaceInProcess, Slug: NeedRequired, Payload: NeedOptional, PayloadLabel: "<path>"},

	{ID: "board upsert", Place: PlacePrime, Writes: true, Payload: NeedRequired, PayloadLabel: boardPayloadLabel},
	{ID: "board upsert-batch", Place: PlacePrime, Writes: true, Payload: NeedRequired, PayloadLabel: boardPayloadLabel},
	{ID: "board promote", Place: PlacePrime, Writes: true, Payload: NeedRequired, PayloadLabel: boardPayloadLabel,
		Flags: []FlagSpec{{Name: "recipe", Kind: FlagSingle}}},
	{ID: "board set-status", Place: PlacePrime, Writes: true, Payload: NeedRequired, PayloadLabel: boardPayloadLabel},
	{ID: "board set-deps", Place: PlacePrime, Writes: true, Payload: NeedRequired, PayloadLabel: boardPayloadLabel},
	{ID: "board remove", Place: PlacePrime, Writes: true, Payload: NeedRequired, PayloadLabel: boardPayloadLabel},
	{ID: configRowID, Place: PlacePrime, Writes: true, Payload: NeedRequired, PayloadLabel: "<module>",
		Flags: []FlagSpec{{Name: flagSet, Kind: FlagRepeated}, {Name: flagUnset, Kind: FlagRepeated}, {Name: flagLayer, Kind: FlagSingle}, whyFlag}},
	{ID: "tender pause", Place: PlacePrime, Writes: true, Slug: NeedOptional, SlugIsArgument: true,
		Flags: []FlagSpec{{Name: "grace", Kind: FlagSingle}, {Name: "hold", Kind: FlagSingle}, whyFlag}},
	{ID: "tender resume", Place: PlacePrime, Writes: true, Slug: NeedOptional, SlugIsArgument: true, Flags: []FlagSpec{whyFlag}},
	{ID: "tender revive", Place: PlacePrime, Writes: true, Slug: NeedOptional, SlugIsArgument: true},
	{ID: "drift defer", Place: PlacePrime, Writes: true, Slug: NeedRequired, SlugIsArgument: true, OrchSends: true},
	{ID: "loom resume", Place: PlaceTaskWorktree, Writes: true, Slug: NeedRequired,
		Flags: []FlagSpec{{Name: "no-wait", Kind: FlagSwitch}, whyFlag}},
}

// Rows returns the table's rows, reads first.
func Rows() []Row {
	return append([]Row(nil), table...)
}

// OrchMaySend reports whether an orch of the owning hub may send a request of the row whose verb path is id.
func OrchMaySend(id string) bool {
	return slices.ContainsFunc(table, func(row Row) bool { return row.ID == id && row.OrchSends })
}

// OrchRows answers the verb paths of the rows an orch of the owning hub may send, in table order.
func OrchRows() []string {
	var ids []string
	for _, row := range table {
		if row.OrchSends {
			ids = append(ids, row.ID)
		}
	}
	return ids
}

// FlagKindOf answers the kind of the flag name among the rows whose verb path is id, and whether any of them declares it.
// It serves a caller that parses a command line before it knows which of the config verb's two rows a request takes.
func FlagKindOf(id, name string) (FlagKind, bool) {
	for _, row := range table {
		if row.ID != id {
			continue
		}
		if spec, declared := row.flag(name); declared {
			return spec.Kind, true
		}
	}
	return FlagSwitch, false
}

// flag answers the row's declaration of the flag name, and whether it declares it.
func (r Row) flag(name string) (FlagSpec, bool) {
	for _, spec := range r.Flags {
		if spec.Name == name {
			return spec, true
		}
	}
	return FlagSpec{}, false
}

// usage renders the row as a command line after `lym sandbox <shortname>`.
func (r Row) usage() string {
	words := []string{r.ID}
	switch r.Slug {
	case NeedRequired:
		words = append(words, "<slug>")
	case NeedOptional:
		words = append(words, "[<slug>]")
	}
	switch r.Payload {
	case NeedRequired:
		words = append(words, r.PayloadLabel)
	case NeedOptional:
		words = append(words, "["+r.PayloadLabel+"]")
	}
	for _, spec := range r.Flags {
		switch spec.Kind {
		case FlagSwitch:
			words = append(words, "[--"+spec.Name+"]")
		case FlagSingle:
			words = append(words, "[--"+spec.Name+" <value>]")
		case FlagRepeated:
			words = append(words, "[--"+spec.Name+" <value>]...")
		}
	}
	return strings.Join(words, " ")
}

// placeText says where a row runs, for the help text.
func (r Row) placeText() string {
	switch r.Place {
	case PlaceTaskWorktree:
		return "in the task worktree of <slug>"
	case PlaceInProcess:
		return "on the host, with no child"
	}
	return "in the prime"
}

// HelpText renders every row of the table, where each runs, and the refused config writes, for `lym sandbox --help`.
func HelpText() string {
	var text strings.Builder
	section := func(title string, writes bool) {
		fmt.Fprintf(&text, "\n%s\n", title)
		for _, row := range table {
			if row.Writes == writes {
				fmt.Fprintf(&text, "  %s  (%s)\n", row.usage(), row.placeText())
			}
		}
	}
	section("Reads, admitted whatever the sandbox's tenting:", false)
	section("Writes, admitted only while the tenting of the sandbox's prime is on:", true)
	fmt.Fprintf(&text, "  The one write admitted otherwise: config %s --%s %s=true --%s %s --%s <reason>\n",
		shuttleModule(), flagSet, tentingKey, flagLayer, configengine.LayerDefault, flagWhy)
	fmt.Fprintf(&text, "\nA config row with none of --%s, --%s, --%s and --%s is refused, so no editor opens.\n",
		flagPrint, flagResolved, flagSet, flagUnset)
	text.WriteString("\nRefused config writes, judged before the child runs:\n")
	for _, rule := range configRules() {
		fmt.Fprintf(&text, "  - %s\n", rule)
	}
	text.WriteString("\nA run session of the owning hub may send every row; an orch of that hub sends " +
		strings.Join(OrchRows(), ", ") + " alone.\n")
	text.WriteString("A flag no row declares, and any flag that names a file, is refused.\n")
	text.WriteString("A slug is admitted only as the plain name of a started task's worktree.\n")
	text.WriteString("A records <path> opens with one of: " + strings.Join(recordsRoots, ", ") + "; with no path the row lists them.\n")
	return text.String()
}
