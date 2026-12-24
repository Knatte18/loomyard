// renametooling.go checks that the hub's rename tools run on this machine.
// The check is due before a batch with a symbol Rename pair starts.

package weaverengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// ErrRenameToolMissing is the sentinel error a rename-tool refusal wraps.
// It also applies when a rename check fails.
var ErrRenameToolMissing = errors.New("the batch holds a symbol Rename pair and the hub has no runnable rename tool")

// RenameTooling is the hub's structure-aware rename tools and the checks that prove they run on this machine.
type RenameTooling struct {
	// Tools are the hub's rename tools, set with `lym config language`; empty for none.
	Tools []string
	// Checks are the commands that check the rename tools, set with `lym config language`; empty for none.
	Checks []string
	// Run runs one check; nil runs it through the platform shell.
	Run languageconfig.RenameCheckRunner
}

// CheckRenameTooling returns nil when no card in cards holds a symbol Rename pair.
// It also returns nil when rename lists a tool and every check in rename.Checks passes when run from dir.
// Otherwise it returns an error that wraps ErrRenameToolMissing and names the first symbol pair and its card.
// A failed check's error also wraps languageconfig.ErrRenameToolUnrunnable.
func CheckRenameTooling(plan *planparser.Plan, cards []planparser.Card, rename RenameTooling, dir string) error {
	for _, card := range cards {
		pairs := planparser.SymbolRenamePairs(plan, []planparser.Card{card})
		if len(pairs) == 0 {
			continue
		}
		if len(rename.Tools) == 0 {
			return fmt.Errorf("%w: symbol pair %s -> %s on card %s; way forward: set %s with \"lym config language\" from the prime, or recast the card", ErrRenameToolMissing, pairs[0].Old, pairs[0].New, card.ID(), renameToolsKeyName())
		}
		run := rename.Run
		if run == nil {
			run = languageconfig.RunRenameCheck
		}
		if err := languageconfig.CheckRenameTools(rename.Checks, dir, run); err != nil {
			// The pair follows the cause, so a stop reason that clips the text keeps the quoted output.
			return fmt.Errorf("%w: %w (symbol pair %s -> %s on card %s); way forward: make the rename tool run on this machine, or correct %s with \"lym config language\" from the prime, after fixing any config file the cause names", ErrRenameToolMissing, err, pairs[0].Old, pairs[0].New, card.ID(), languageconfig.RenameChecksKeyName())
		}
		return nil
	}
	return nil
}

// RenameCheckNotice returns a warning that the rename tool was not checked, or the empty string when none is due.
// It is due when rename lists a tool and no check, and a card holds a symbol Rename pair.
// The warning names the first such pair and its card, and refuses nothing.
func RenameCheckNotice(plan *planparser.Plan, cards []planparser.Card, rename RenameTooling) string {
	if len(rename.Tools) == 0 || len(rename.Checks) > 0 {
		return ""
	}
	for _, card := range cards {
		if pairs := planparser.SymbolRenamePairs(plan, []planparser.Card{card}); len(pairs) > 0 {
			return fmt.Sprintf("the rename tool was not checked for symbol pair %s -> %s on card %s: %s is empty; set it with \"lym config language\" from the prime", pairs[0].Old, pairs[0].New, card.ID(), languageconfig.RenameChecksKeyName())
		}
	}
	return ""
}
