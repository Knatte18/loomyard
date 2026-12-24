// prompt.go composes each seat's stencil value map, its filled prompt and its shuttle spec.

package seatengine

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// noneValue is what a list marker renders when its list is empty.
const noneValue = "(none)"

// strandNames returns the full strand name each seat of table takes, keyed by seat name.
// The names are deterministic, so seats address each other by them before any strand exists.
func strandNames(geom Geometry, table Table) (map[string]string, error) {
	names := make(map[string]string, len(table.Seats))
	for _, seat := range table.Seats {
		name, err := agentname.Format(geom.Shortname, geom.Slug, SeatRole(table.RolePrefix, seat.Name))
		if err != nil {
			return nil, fmt.Errorf("seatengine: seat %q: %w", table.seatLabel(seat), err)
		}
		names[seat.Name] = name
	}
	return names, nil
}

// joinLines joins items one per line, or renders noneValue for an empty list.
func joinLines(items []string) string {
	if len(items) == 0 {
		return noneValue
	}
	return strings.Join(items, "\n")
}

// seatValues returns the value map seat's stencil is filled from.
// The map takes the table's values, then the seat's own, then every reserved marker.
// names maps each seat name to its full strand name.
// A chair's parent directive names the run's parent, in the table's ParentForm.
// An advisor's names the chair and is never interactive.
// An assistant's is the no-parent variant, since it sends no message.
// Every seat's edit directive is its engine's own copy, in that engine's tool wording.
func seatValues(geom Geometry, table Table, seat Seat, names map[string]string) (map[string]string, error) {
	values := make(map[string]string, len(table.Values)+len(seat.Values)+len(reservedMarkers))
	maps.Copy(values, table.Values)
	maps.Copy(values, seat.Values)

	var parent string
	var err error
	switch {
	case seat.Name == leadName:
		parent, err = leadParentDirective(geom.StencilsDir, geom.ParentName, table)
	case seat.Assistant:
		parent, err = parentdirective.Directive(geom.StencilsDir, "", false)
	default:
		parent, err = parentdirective.Directive(geom.StencilsDir, names[leadName], false)
	}
	label := table.seatLabel(seat)
	if err != nil {
		return nil, fmt.Errorf("seatengine: seat %q: %w", label, err)
	}
	edit, err := editdirective.Directive(geom.StencilsDir, seat.stencilEngine(geom.DefaultEngine))
	if err != nil {
		return nil, fmt.Errorf("seatengine: seat %q: %w", label, err)
	}

	var advisors []string
	for _, other := range table.Seats {
		if other.Name != leadName {
			advisors = append(advisors, names[other.Name])
		}
	}

	values[parentdirective.MarkerName] = parent
	values[editdirective.MarkerName] = edit
	values["seat_name"] = names[seat.Name]
	values["chair_name"] = names[leadName]
	values["advisor_names"] = joinLines(advisors)
	values["assistants"] = assistantList(geom, table, names)
	values["inputs"] = joinLines(seat.Inputs)
	values["outputs"] = joinLines(seat.Outputs)
	values["output_files"] = joinLines(slices.Concat(seat.Outputs, seat.SubagentReports))
	values["worktree_root"] = geom.WorktreeRoot
	values["anchor_path"] = geom.AnchorPath
	values["stencils_dir"] = geom.StencilsDir

	for _, name := range reservedMarkers {
		if _, filled := values[name]; !filled {
			return nil, fmt.Errorf("seatengine: seat %q: reserved marker %q has no value", label, name)
		}
	}
	return values, nil
}

// leadParentDirective returns the parent directive of table's lead in table's ParentForm, naming parentName.
func leadParentDirective(stencilsDir, parentName string, table Table) (string, error) {
	switch table.ParentForm {
	case ParentAsk:
		return parentdirective.Ask(stencilsDir, parentName)
	case ParentHandBack:
		return parentdirective.HandBack(stencilsDir, parentName)
	}
	return parentdirective.Directive(stencilsDir, parentName, table.Interactive)
}

// Prompts returns the prompt every seat of table reads at a fresh start, keyed by seat name, and starts nothing.
// The lead's prompt ends with the table's Amendment.
// It validates table against geom.StencilsDir and geom.DefaultEngine,
// so a table that would be refused at start is refused here.
func Prompts(geom Geometry, table Table) (map[string]string, error) {
	if err := table.Validate(geom.StencilsDir, geom.DefaultEngine); err != nil {
		return nil, err
	}
	names, err := strandNames(geom, table)
	if err != nil {
		return nil, err
	}
	prompts := make(map[string]string, len(table.Seats))
	for _, seat := range table.Seats {
		values, err := seatValues(geom, table, seat, names)
		if err != nil {
			return nil, err
		}
		prompt, err := composeSeatPrompt(geom, table, seat, values)
		if err != nil {
			return nil, err
		}
		prompts[seat.Name] = amendLeadPrompt(table, seat, prompt)
	}
	return prompts, nil
}

// Specs returns the shuttle spec every seat of table starts with at a fresh start, keyed by seat name.
// It starts nothing.
// Each spec is the one the engine starts the seat with, short of the lead's held-turn notice deferral.
// Each is rendered for its seat's engine, and the prompts are Prompts' own.
// It validates table against geom.StencilsDir and geom.DefaultEngine,
// so a table that would be refused at start is refused here.
func Specs(geom Geometry, table Table) (map[string]shuttleengine.Spec, error) {
	prompts, err := Prompts(geom, table)
	if err != nil {
		return nil, err
	}
	specs := make(map[string]shuttleengine.Spec, len(table.Seats))
	for _, seat := range table.Seats {
		specs[seat.Name] = seatSpec(table, seat, prompts[seat.Name], seat.stencilEngine(geom.DefaultEngine))
	}
	return specs, nil
}

// CheckMarkers checks that a value fills every top-level marker of every seat's stencil and of every block it includes.
// The stencil and its blocks are read from stencilsDir, with the engine block for the seat's engine.
// defaultEngine is the engine a seat whose model choice names none runs on.
// A non-blank table or seat value, a name in Optional or a marker the engine fills itself fills a marker.
// So a table that passes composes no prompt with an unfilled marker.
// The first seat with an unfilled marker is refused naming its strand role, its stencil and every unfilled marker.
// Such a marker means the stencils are newer than the running binary, as after a version skew.
// Otherwise a value is blank.
// The refusal names both causes and a way forward for each:
// a binary that fills the marker, or text for the blank value.
// It applies none of the table's validation rules, and it starts nothing.
// An assistant whose engine lacks an engine block its stencil includes is passed over.
// The missing block keeps it from starting instead.
func (t Table) CheckMarkers(stencilsDir, defaultEngine string) error {
	for _, seat := range t.Seats {
		label := t.seatLabel(seat)
		body, blocks, err := readStencilSet(stencilsDir, seat.stencilEngine(defaultEngine), label, seat.Stencil)
		var missing *stencilstore.MissingEngineBlockError
		if seat.Assistant && errors.As(err, &missing) {
			continue
		}
		if err != nil {
			return err
		}
		var unfilled []string
		for _, source := range append([][]byte{body}, slices.Collect(maps.Values(blocks))...) {
			markers, err := stencil.TopLevelMarkers(source)
			if err != nil {
				return fmt.Errorf("seatengine: seat %q: stencil %q: %w", label, seat.Stencil, err)
			}
			for _, marker := range markers {
				if !t.fills(seat, marker) && !slices.Contains(unfilled, marker) {
					unfilled = append(unfilled, marker)
				}
			}
		}
		if len(unfilled) > 0 {
			slices.Sort(unfilled)
			return fmt.Errorf("seatengine: seat %q: stencil %q has marker(s) %s that no value fills, because the stencils in %s are newer than this lym binary or a value is blank; way forward: re-step with a lym binary that fills them, or give the blank value text", label, seat.Stencil, strings.Join(unfilled, ", "), stencilsDir)
		}
	}
	return nil
}

// fills reports whether a value fills marker in seat's stencil.
// The marker is filled when Optional names it or the engine fills it itself.
// Otherwise the seat's value, or the table's when the seat has none, must not be blank.
func (t Table) fills(seat Seat, marker string) bool {
	if slices.Contains(t.Optional, marker) || slices.Contains(reservedMarkers, marker) {
		return true
	}
	value, inSeat := seat.Values[marker]
	if !inSeat {
		value = t.Values[marker]
	}
	return strings.TrimSpace(value) != ""
}

// amendLeadPrompt returns prompt followed by the table's Amendment when seat is the lead.
// For any other seat it returns prompt unchanged.
func amendLeadPrompt(table Table, seat Seat, prompt string) string {
	if seat.Name != leadName {
		return prompt
	}
	return prompt + table.Amendment
}

// composeSeatPrompt reads seat's stencil and every block it includes from geom.StencilsDir.
// It reads the engine block for the seat's engine, and it fills them from values.
// A marker named in table's Optional renders as nothing when its value is empty, in the stencil and in every block.
func composeSeatPrompt(geom Geometry, table Table, seat Seat, values map[string]string) (string, error) {
	label := table.seatLabel(seat)
	body, blocks, err := readStencilSet(geom.StencilsDir, seat.stencilEngine(geom.DefaultEngine), label, seat.Stencil)
	if err != nil {
		return "", err
	}
	filled, err := stencil.FillWith(body, blocks, values, table.Optional)
	if err != nil {
		return "", fmt.Errorf("seatengine: seat %q: fill stencil %q: %w", label, seat.Stencil, err)
	}
	return string(filled), nil
}

// seatSpec returns the shuttle spec that runs seat with prompt, rendered for promptEngine.
// Only the chair is interactive.
// Every seat after the lead keeps its pane and holds its turn end quietly unless it is a required advisor.
// A seat's own Timeout, when non-zero, bounds its run in place of the table's.
// Only the chair carries the table's DeadlineNotice.
// Every seat of a table declares the own-window anchor with the table's window group and seat count.
// The seat's gate rides the start call, not the spec.
func seatSpec(table Table, seat Seat, prompt, promptEngine string) shuttleengine.Spec {
	isChair := seat.Name == leadName
	timeout := table.Timeout
	if seat.Timeout != 0 {
		timeout = seat.Timeout
	}
	var deadlineNotice shuttleengine.DeadlineNotice
	if isChair {
		deadlineNotice = table.DeadlineNotice
	}
	return shuttleengine.Spec{
		Prompt:         prompt,
		PromptEngine:   promptEngine,
		OutputFiles:    slices.Clone(seat.Outputs),
		ModelChoice:    seat.ModelChoice,
		ForkSubagents:  seat.ForkSubagents,
		ForkTargetDir:  seat.ForkTargetDir,
		Requires:       slices.Clone(seat.Requires),
		Interactive:    isChair && table.Interactive,
		QuietHold:      !isChair && !seat.Required,
		KeepPane:       !isChair,
		Segment:        table.Segment,
		Role:           SeatRole(table.RolePrefix, seat.Name),
		Round:          table.Round,
		RowName:        table.RowName,
		Timeout:        timeout,
		DeadlineNotice: deadlineNotice,
		ConfigRole:     seat.ConfigRole,
		Skills:         slices.Clone(seat.Skills),
		Display:        render.Display{Anchor: render.AnchorOwnWindow, Window: tableWindow(table), WindowSize: len(table.Seats)},
	}
}

// tableWindow returns the window group the seats of table's instance declare.
// It is the role prefix, with `-` and the round appended when the round is set.
// Two rounds of one table therefore never share a group.
// A table of one seat returns "", which gives its seat a window to itself named by its role.
func tableWindow(table Table) string {
	if len(table.Seats) == 1 {
		return ""
	}
	if table.Round == "" {
		return table.RolePrefix
	}
	return table.RolePrefix + "-" + table.Round
}

// seatGate returns the gate seat runs under: the table's for the chair, the seat's own for an advisor.
func seatGate(table Table, seat Seat) shuttleengine.GateSpec {
	if seat.Name == leadName {
		return table.Gate
	}
	return seat.Gate
}
