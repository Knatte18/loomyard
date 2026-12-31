// yesstep.go keeps the operator's step for what the tents may not use before a yes: one user note per machine.
// That is a login, or a command that runs outside them.

package tentengine

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/machinename"
)

// yesStepPrefix starts the slug of the step; the machine's name ends it, since each machine has a camp of its own.
const yesStepPrefix = "tent-login-"

// yesStep is this machine's step on the hub's board.
type yesStep struct {
	board   *boardengine.Board
	machine string
	slug    string
	// note is the step as the board holds it, and found reports whether it holds one.
	note  boardengine.Task
	found bool
}

// open reports whether the step waits for the operator.
func (s yesStep) open() bool {
	return s.found && !boardengine.IsDoneStatus(s.note.Status)
}

// readYesStep returns this machine's step on the hub's board.
func readYesStep(geometry Geometry) (yesStep, error) {
	machine, err := machinename.Name()
	if err != nil {
		return yesStep{}, err
	}
	board, err := boardengine.OpenHub(geometry.HubPath)
	if err != nil {
		return yesStep{}, err
	}
	slug := boardengine.BranchSlug(yesStepPrefix + strings.ToLower(machine))
	slug = strings.TrimRight(slug[:min(len(slug), boardengine.MaxSlugLength)], "-")
	note, found, err := board.GetTask(slug)
	return yesStep{board: board, machine: machine, slug: slug, note: note, found: found}, err
}

// fileYesStep files the step that has the operator say yes in a terminal, or opens it again when it was done.
// An open step that names the present command is left as it is.
func fileYesStep(geometry Geometry) error {
	step, err := readYesStep(geometry)
	if err != nil {
		return err
	}
	command := upCommand(geometry)
	if step.open() && strings.Contains(step.note.Body, "\n"+command+"\n") {
		return nil
	}
	_, err = step.board.WithWhy("the hub's camp needs a yes that only the operator gives").UpsertTask(map[string]any{
		"slug":   step.slug,
		"title":  "Agree to what the tents use on " + step.machine,
		"kind":   boardengine.KindNote,
		"labels": []string{boardengine.UserType},
		"body": fmt.Sprintf("The tents of this hub do not start on the machine `%s` before you agree to what they use: a login, or a command that runs outside them.\n\n"+
			"Run this in a terminal there, read what it shows and answer it:\n\n```\n%s\n```\n\n"+
			"lym closes this note once the camp serves its tents. When you turn the tent switches off instead, set this note done by hand.\n", step.machine, command),
	})
	if err != nil || !step.found || step.open() {
		return err
	}
	return step.board.SetStatus(step.slug, nil)
}

// closeYesStep marks this machine's open step done, since the camp runs; with no open step it writes nothing.
func closeYesStep(geometry Geometry) error {
	step, err := readYesStep(geometry)
	if err != nil || !step.open() {
		return err
	}
	done := boardengine.StatusDone
	return step.board.WithWhy("the hub's camp runs").SetStatus(step.slug, &done)
}
