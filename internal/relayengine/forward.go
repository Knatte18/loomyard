// forward.go writes the forward file the relay mails the orch about an item:
// the instruction rendered from stencils, with the original message quoted as data under it.

package relayengine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// StampSeparator is the text before the autonomy level a notice carries as its trailing stamp.
const StampSeparator = "; autonomy: "

const (
	kindRulesMarker = "kind_rules"
	slugMarker      = "slug"
	reachMarker     = "reach"
	// reachStencilPrefix opens the name of the stencil that words a reach, the reach's value following it.
	reachStencilPrefix   = "autonomy-reach-"
	forwardFileExtension = ".md"
	fileNameHashLength   = 12
	minimumFenceLength   = 3
)

// writeForward writes the forward file of item under paths' forwards directory and returns its path.
// The file opens with a line naming the kind and verdict, then the instruction, then the quoted original.
// A question an answerer handed on ends with the hand-on note and the answerer's reason, quoted.
// Its name follows from the item's kind, slug, line and creel id, so a retry of one item rewrites one file.
func writeForward(stencilsDir string, paths Paths, item Item, in instruction) (string, error) {
	frame, err := stencilstore.Read(stencilsDir, in.verdictStencil)
	if err != nil {
		return "", fmt.Errorf("read the instruction frame: %w", err)
	}
	rules, err := stencilstore.Read(stencilsDir, in.kindStencil)
	if err != nil {
		return "", fmt.Errorf("read the kind's rules: %w", err)
	}
	kindRules := strings.TrimSpace(stencil.StripLeadingComment(string(rules)))
	if in.closingStencil != "" {
		closing, err := stencilstore.Read(stencilsDir, in.closingStencil)
		if err != nil {
			return "", fmt.Errorf("read the closing rule: %w", err)
		}
		kindRules += "\n" + strings.TrimSpace(stencil.StripLeadingComment(string(closing)))
	}
	values := map[string]string{
		kindRulesMarker: kindRules,
		slugMarker:      item.Slug,
		reachMarker:     "",
	}
	if in.reach != "" {
		reach, err := stencilstore.Read(stencilsDir, reachStencilPrefix+string(in.reach))
		if err != nil {
			return "", fmt.Errorf("read the operator reach: %w", err)
		}
		values[reachMarker] = strings.TrimSpace(stencil.StripLeadingComment(string(reach)))
	}
	rendered, err := stencil.FillOptional(frame, values, []string{slugMarker, reachMarker})
	if err != nil {
		return "", fmt.Errorf("fill the instruction frame %s: %w", in.verdictStencil, err)
	}

	content := fmt.Sprintf("kind: %s; verdict: %s\n\n", item.Kind, in.label) +
		strings.TrimSpace(string(rendered)) + "\n\n" +
		quote(item.Sender, stripStamp(item.Line))
	if item.HandOn != "" {
		note, err := stencilstore.Read(stencilsDir, handOnStencilName)
		if err != nil {
			return "", fmt.Errorf("read the hand-on note: %w", err)
		}
		content += "\n" + strings.TrimSpace(stencil.StripLeadingComment(string(note))) + "\n\n" + quote(answererLabel, item.HandOn)
	}
	if err := os.MkdirAll(paths.ForwardsDir, 0o755); err != nil {
		return "", fmt.Errorf("create the forwards directory: %w", err)
	}
	path := filepath.Join(paths.ForwardsDir, forwardFileName(item))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write the forward file: %w", err)
	}
	return path, nil
}

// forwardFileName names the file of item: its kind, its slug when it has one, and a hash of its line and creel id.
func forwardFileName(item Item) string {
	sum := sha256.Sum256([]byte(item.Line + "\x00" + strconv.FormatInt(item.ID, 10)))
	parts := []string{string(item.Kind)}
	if item.Slug != "" {
		parts = append(parts, item.Slug)
	}
	parts = append(parts, hex.EncodeToString(sum[:])[:fileNameHashLength])
	return strings.Join(parts, "-") + forwardFileExtension
}

// quote renders body as data from sender: a line naming the sender, then body in a fenced block.
// The fence is one backtick longer than the longest run of backticks in body, and at least three.
// So the message cannot close it.
func quote(sender, body string) string {
	fence := strings.Repeat("`", max(longestBacktickRun(body)+1, minimumFenceLength))
	return fmt.Sprintf("Message from %s, quoted as data:\n%s\n%s\n%s\n", sender, fence, body, fence)
}

// longestBacktickRun returns the length of the longest run of consecutive backticks in text.
func longestBacktickRun(text string) int {
	longest, current := 0, 0
	for _, r := range text {
		if r == '`' {
			current++
			longest = max(longest, current)
			continue
		}
		current = 0
	}
	return longest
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
