// renametooling.go holds the rename-tool check a batch holding a symbol Rename pair passes before it begins,
// and the warning for a hub that lists a rename tool and no check of it.

package websterengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
)

// ErrRenameToolMissing is the sentinel error a rename-tool refusal wraps.
// It applies when a batch holds a symbol Rename pair and the hub lists no rename tool or a rename check fails.
var ErrRenameToolMissing = errors.New("the batch holds a symbol Rename pair and the hub has no runnable rename tool")

// RenameTooling is the hub's structure-aware rename tools and the checks that prove they run on this machine.
type RenameTooling struct {
	// Tools are the language.rename_tools rules an implementer prompt renders; empty for none.
	Tools []string
	// Checks are the language.rename_checks commands; empty for none.
	Checks []string
	// Run runs one check; nil runs it through the platform shell.
	Run languageconfig.RenameCheckRunner
}

// CheckRenameTooling refuses cards holding a symbol Rename pair unless rename lists a tool and every check passes.
// The checks run from dir, and only when a card holds a symbol pair.
// So an implementer is never told to run a tool this machine cannot run.
// A refusal wraps ErrRenameToolMissing and names the first symbol pair and its card.
// It ends with a way forward the caller extends with the step that re-runs it.
// A failed check's refusal also wraps languageconfig.ErrRenameToolUnrunnable.
// A check that no tenter could start wraps languageconfig.ErrRenameCheckUnconfined instead,
// and its refusal ends with that error's way forward.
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
			if errors.Is(err, languageconfig.ErrRenameCheckUnconfined) {
				// The cause comes last, so its way forward closes the refusal.
				return fmt.Errorf("%w: symbol pair %s -> %s on card %s: %w", ErrRenameToolMissing, pairs[0].Old, pairs[0].New, card.ID(), err)
			}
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

// renameToolRefusal runs CheckRenameTooling over batch from dir and names the batch in a refusal.
// The refusal's way forward ends in a re-run of the webster verb that verb names.
func renameToolRefusal(plan *planparser.Plan, batch batcher.Batch, rename RenameTooling, dir, verb string) error {
	err := CheckRenameTooling(plan, batch.Cards, rename, dir)
	if err == nil {
		return nil
	}
	number, slug := runplan.BatchIdentity(batch)
	return fmt.Errorf("webster: batch %02d-%s: %w, then re-run `lym webster %s %d`", number, slug, err, verb, number)
}
