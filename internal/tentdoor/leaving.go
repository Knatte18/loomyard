// leaving.go is the side inside the tent: it tells which calls leave, and turns the files they name into input.

package tentdoor

import (
	"fmt"
	"os"
	"strconv"
)

// Outgoing is a call on its way out of a tent.
type Outgoing struct {
	// Words are the words after `lym`.
	Words []string
	// Input is what the command reads, open for reading; the caller closes it.
	Input *os.File
}

// Leaving returns the call that words, those after `lym`, make outside the tent, and whether they make one.
// A call that is not on the list, that asks for help or that gives a flag its command lacks stays in the tent.
// input is the process's own input, which the call gets only when its command reads it.
// An error is a refusal, which names its way forward.
func Leaving(words []string, input *os.File) (out Outgoing, leaves bool, err error) {
	row, rest, found := findRow(words)
	if !found {
		return Outgoing{}, false, nil
	}
	read, err := readCall(row, rest)
	if err != nil {
		return Outgoing{}, false, nil
	}
	// The tent does not know whose it is, so a flag of an orch alone is judged outside.
	if err := read.refusedFlag(OrchOnly); err != nil {
		return Outgoing{}, true, err
	}

	twoInputs := fmt.Errorf("tent: `lym %s` takes one input from inside a tent; way forward: give one file or the input, and what is left in a call of its own", row.Command)
	readsInput, content := row.ReadsInput, ""
	for i, flag := range read.flags {
		switch flag.Kind {
		case InputSwitch:
			// A value that is no truth value counts as not set, and the command refuses it.
			on, _ := strconv.ParseBool(flag.value)
			readsInput = readsInput || on
		case TextOrInput:
			readsInput = readsInput || flag.value == inputPath
		case Content:
			switch flag.value {
			case inputPath:
				readsInput = true
			case "":
			default:
				if content != "" {
					return Outgoing{}, true, twoInputs
				}
				content = flag.value
				read.flags[i].value = inputPath
			}
		}
	}
	if readsInput && content != "" {
		return Outgoing{}, true, twoInputs
	}

	out = Outgoing{Words: read.words(), Input: input}
	if !readsInput {
		path := os.DevNull
		if content != "" {
			path = content
		}
		if out.Input, err = os.Open(path); err != nil {
			return Outgoing{}, true, fmt.Errorf("tent: the input of `lym %s` cannot be opened: %w; way forward: name a file this tent can read", row.Command, err)
		}
	}
	return out, true, nil
}
