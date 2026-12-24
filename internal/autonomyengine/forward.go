// forward.go writes the forward file the module mails the orch about an item, and prunes the old ones:
// the instruction rendered from stencils, with the item's text quoted as data under it.

package autonomyengine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// The names a forward file's stencils are built from.
const (
	verdictStencilPrefix = "autonomy-verdict-"
	kindStencilPrefix    = "autonomy-kind-"
	kindRulesMarker      = "kind_rules"
	slugMarker           = "slug"
	reachMarker          = "reach"
	// reachStencilPrefix opens the name of the stencil that words a reach, the reach's value following it.
	reachStencilPrefix = "autonomy-reach-"
)

const (
	// forwardLinePrefix opens every line the module mails the orch.
	forwardLinePrefix    = "[autonomy]"
	forwardFileExtension = ".md"
	fileNameHashLength   = 12
	minimumFenceLength   = 3
)

// forwardRetention is how long a forward file stays after its last write.
// The module sees no settle of what it mails, so the bound is what removes the file.
const forwardRetention = 7 * 24 * time.Hour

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
// It records a hub event for the mail.
func (m *Module) mail(it item, orch string, verdict stopclass.Verdict) error {
	path, err := writeForward(m.deps.StencilsDir, m.deps.Paths, it, verdict, m.deps.Sender)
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

// writeForward writes the forward file of it under paths' forwards directory and returns its path.
// The file opens with a line naming the kind and verdict, then the instruction, then the item's text quoted as sender's.
// Its name follows from the item's kind and text, so a retry of one item rewrites one file.
func writeForward(stencilsDir string, paths Paths, it item, verdict stopclass.Verdict, sender string) (string, error) {
	frameName := verdictStencilPrefix + string(verdict)
	frame, err := stencilstore.Read(stencilsDir, frameName)
	if err != nil {
		return "", fmt.Errorf("read the instruction frame: %w", err)
	}
	rules, err := stencilstore.Read(stencilsDir, kindStencilPrefix+it.kind)
	if err != nil {
		return "", fmt.Errorf("read the kind's rules: %w", err)
	}
	values := map[string]string{
		kindRulesMarker: strings.TrimSpace(stencil.StripLeadingComment(string(rules))),
		slugMarker:      it.slug,
		reachMarker:     "",
	}
	if it.reach != "" {
		reach, err := stencilstore.Read(stencilsDir, reachStencilPrefix+string(it.reach))
		if err != nil {
			return "", fmt.Errorf("read the operator reach: %w", err)
		}
		values[reachMarker] = strings.TrimSpace(stencil.StripLeadingComment(string(reach)))
	}
	rendered, err := stencil.FillOptional(frame, values, []string{slugMarker, reachMarker})
	if err != nil {
		return "", fmt.Errorf("fill the instruction frame %s: %w", frameName, err)
	}
	content := fmt.Sprintf("kind: %s; verdict: %s\n\n", it.kind, verdict) +
		strings.TrimSpace(string(rendered)) + "\n\n" + quote(sender, it.line)
	if err := os.MkdirAll(paths.ForwardsDir, 0o755); err != nil {
		return "", fmt.Errorf("create the forwards directory: %w", err)
	}
	sum := sha256.Sum256([]byte(it.line))
	path := filepath.Join(paths.ForwardsDir, it.kind+"-"+hex.EncodeToString(sum[:])[:fileNameHashLength]+forwardFileExtension)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write the forward file: %w", err)
	}
	return path, nil
}

// quote renders body as data from sender: a line naming the sender, then body in a fenced block.
// The fence is one backtick longer than the longest run of backticks in body, and at least three.
// So the text cannot close it.
func quote(sender, body string) string {
	longest, current := 0, 0
	for _, r := range body {
		if r != '`' {
			current = 0
			continue
		}
		current++
		longest = max(longest, current)
	}
	fence := strings.Repeat("`", max(longest+1, minimumFenceLength))
	return fmt.Sprintf("Message from %s, quoted as data:\n%s\n%s\n%s\n", sender, fence, body, fence)
}

// pruneForwards removes, at now, each file under dir whose last write is at least as old as a forward file's retention.
// An absent directory holds nothing to prune.
func pruneForwards(dir string, now time.Time) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("list the forwards directory: %w", err)
	}
	var failures []error
	for _, entry := range entries {
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) || (err == nil && now.Sub(info.ModTime()) < forwardRetention) {
			continue
		}
		if err == nil {
			err = os.RemoveAll(filepath.Join(dir, entry.Name()))
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, fmt.Errorf("remove the forward file %s: %w", entry.Name(), err))
		}
	}
	return errors.Join(failures...)
}
