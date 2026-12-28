// forward.go mails the orch an item: one line naming the forward file that holds the item under its instruction.

package autonomyengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/forwardfile"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// The names a forward file's stencils are built from.
const (
	verdictStencilPrefix = "autonomy-verdict-"
	kindStencilPrefix    = "autonomy-kind-"
)

// forwardLinePrefix opens every line the module mails the orch.
const forwardLinePrefix = "[autonomy]"

// item is one thing the module mails the orch: its kind, the entry it concerns and its text.
type item struct {
	// kind names the item's kind stencil.
	kind string
	// slug is the entry the item concerns, empty for an item about several.
	slug string
	// line is the item's text, quoted as data in the forward file.
	line string
	// reach is the channel the instruction names for putting the item to the operator, empty for none.
	reach stopclass.Reach
}

// mail writes the forward file of it under the instruction of verdict and mails orch one line naming the file.
// The file's name follows from the item's kind and text, so a retry of one item rewrites one file.
// It records a hub event for the mail.
func (m *Module) mail(it item, orch string, verdict stopclass.Verdict) error {
	path, err := forwardfile.Write(forwardfile.File{
		StencilsDir:  m.deps.StencilsDir,
		Dir:          m.deps.Paths.ForwardsDir,
		NameParts:    []string{it.kind},
		Identity:     it.line,
		Kind:         it.kind,
		Verdict:      string(verdict),
		FrameStencil: verdictStencilPrefix + string(verdict),
		KindStencil:  kindStencilPrefix + it.kind,
		Slug:         it.slug,
		Reach:        it.reach,
		Sender:       m.deps.Sender,
		Message:      it.line,
	})
	if err != nil {
		return fmt.Errorf("write the forward file of the %s item: %w", it.kind, err)
	}
	line := fmt.Sprintf("%s %s: %s", forwardLinePrefix, it.kind, path)
	if it.slug != "" {
		line = fmt.Sprintf("%s %s %s: %s", forwardLinePrefix, it.kind, it.slug, path)
	}
	if err := m.deps.Mail(orch, line); err != nil {
		return fmt.Errorf("mail %s the %s item: %w", orch, it.kind, err)
	}
	m.record(it.slug, fmt.Sprintf("mailed %s the %s item with its %s instruction", orch, it.kind, verdict),
		fmt.Sprintf("the %s verdict of the item's row", verdict))
	return nil
}
