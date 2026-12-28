// forward.go writes the forward file the relay mails the orch about an item.
// It cuts the item's stamp and adds the note of a question an answerer handed on.

package relayengine

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/forwardfile"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// StampSeparator is the text before the autonomy level a notice carries as its trailing stamp.
const StampSeparator = "; autonomy: "

// writeForward writes the forward file of item under paths' forwards directory and returns its path.
// The item's line is quoted without its stamp.
// A question an answerer handed on ends with the hand-on note and the answerer's reason, quoted.
// Its name follows from the item's kind, slug, line and creel id, so a retry of one item rewrites one file.
func writeForward(stencilsDir string, paths Paths, item Item, in instruction) (string, error) {
	nameParts := []string{string(item.Kind)}
	if item.Slug != "" {
		nameParts = append(nameParts, item.Slug)
	}
	trailer := ""
	if item.HandOn != "" {
		note, err := stencilstore.Read(stencilsDir, handOnStencilName)
		if err != nil {
			return "", fmt.Errorf("read the hand-on note: %w", err)
		}
		trailer = "\n" + strings.TrimSpace(stencil.StripLeadingComment(string(note))) + "\n\n" + forwardfile.Quote(answererLabel, item.HandOn)
	}
	return forwardfile.Write(forwardfile.File{
		StencilsDir:    stencilsDir,
		Dir:            paths.ForwardsDir,
		NameParts:      nameParts,
		Identity:       item.Line + "\x00" + strconv.FormatInt(item.ID, 10),
		Kind:           string(item.Kind),
		Verdict:        in.label,
		FrameStencil:   in.verdictStencil,
		KindStencil:    in.kindStencil,
		ClosingStencil: in.closingStencil,
		Slug:           item.Slug,
		Reach:          in.reach,
		Sender:         item.Sender,
		Message:        stripStamp(item.Line),
		Trailer:        trailer,
	})
}

// stripStamp returns line without a trailing autonomy stamp.
// It cuts only where what follows the last StampSeparator names an autonomy level.
// A name an earlier build stamped, such as off, counts as one.
func stripStamp(line string) string {
	cut := strings.LastIndex(line, StampSeparator)
	if cut < 0 {
		return line
	}
	if _, named := stopclass.ReadStampedLevel(line[cut+len(StampSeparator):]); !named {
		return line
	}
	return line[:cut]
}
