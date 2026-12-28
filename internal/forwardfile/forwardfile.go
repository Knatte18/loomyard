// Package forwardfile writes and prunes the forward files a dobby's modules mail an orch about an item.
// A forward file holds an instruction rendered from stencils, with the item's text quoted as data under it.
package forwardfile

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

	"github.com/Knatte18/loomyard/internal/markdownquote"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// The markers an instruction frame is filled at.
const (
	kindRulesMarker = "kind_rules"
	slugMarker      = "slug"
	reachMarker     = "reach"
)

const (
	// reachStencilPrefix opens the name of the stencil that words a reach, the reach's value following it.
	reachStencilPrefix = "autonomy-reach-"
	fileExtension      = ".md"
	nameHashLength     = 12
)

// retention is how long a forward file stays after its last write.
// Nothing tells when an orch is done with most items, so the bound is what removes the file.
const retention = 7 * 24 * time.Hour

// File is one forward file and where it goes.
type File struct {
	// StencilsDir is the directory the file's stencils are read from.
	StencilsDir string
	// Dir is the directory the file is written in, which is created when absent.
	Dir string
	// NameParts open the file's name, and Identity is what its hash is taken of.
	// The same parts and identity give the same file.
	NameParts []string
	Identity  string

	// Kind and Verdict name the item's kind and its verdict in the file's first line.
	Kind    string
	Verdict string
	// FrameStencil names the instruction's stencil, and KindStencil the stencil of the kind's rules in it.
	FrameStencil string
	KindStencil  string
	// ClosingStencil names the stencil of a rule that ends the kind's rules, empty for none.
	ClosingStencil string
	// Slug is the entry the item concerns, empty for none.
	Slug string
	// Reach is the channel the instruction names for putting the item to the operator, empty for none.
	Reach stopclass.Reach

	// Sender is who the item's text Message is quoted as.
	Sender  string
	Message string
	// Trailer is text that follows the quoted message as it stands, empty for none.
	Trailer string
}

// Write writes file, over an earlier one of the same name, and returns its path.
func Write(file File) (string, error) {
	instruction, err := file.instruction()
	if err != nil {
		return "", err
	}
	content := fmt.Sprintf("kind: %s; verdict: %s\n\n", file.Kind, file.Verdict) +
		instruction + "\n\n" + Quote(file.Sender, file.Message) + file.Trailer
	if err := os.MkdirAll(file.Dir, 0o755); err != nil {
		return "", fmt.Errorf("create the forwards directory: %w", err)
	}
	path := filepath.Join(file.Dir, file.name())
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write the forward file: %w", err)
	}
	return path, nil
}

// instruction renders the file's instruction from its stencils.
func (file File) instruction() (string, error) {
	frame, err := stencilstore.Read(file.StencilsDir, file.FrameStencil)
	if err != nil {
		return "", fmt.Errorf("read the instruction frame: %w", err)
	}
	kindRules, err := readText(file.StencilsDir, file.KindStencil)
	if err != nil {
		return "", fmt.Errorf("read the kind's rules: %w", err)
	}
	if file.ClosingStencil != "" {
		closing, err := readText(file.StencilsDir, file.ClosingStencil)
		if err != nil {
			return "", fmt.Errorf("read the closing rule: %w", err)
		}
		kindRules += "\n" + closing
	}
	reach := ""
	if file.Reach != "" {
		reach, err = readText(file.StencilsDir, reachStencilPrefix+string(file.Reach))
		if err != nil {
			return "", fmt.Errorf("read the operator reach: %w", err)
		}
	}
	values := map[string]string{kindRulesMarker: kindRules, slugMarker: file.Slug, reachMarker: reach}
	rendered, err := stencil.FillOptional(frame, values, []string{slugMarker, reachMarker})
	if err != nil {
		return "", fmt.Errorf("fill the instruction frame %s: %w", file.FrameStencil, err)
	}
	return strings.TrimSpace(string(rendered)), nil
}

// readText returns the text of the stencil named name in stencilsDir, without its leading comment.
func readText(stencilsDir, name string) (string, error) {
	raw, err := stencilstore.Read(stencilsDir, name)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(stencil.StripLeadingComment(string(raw))), nil
}

// name returns the file's name: its name parts and a hash of its identity.
func (file File) name() string {
	sum := sha256.Sum256([]byte(file.Identity))
	return strings.Join(append(file.NameParts[:len(file.NameParts):len(file.NameParts)], hex.EncodeToString(sum[:])[:nameHashLength]), "-") + fileExtension
}

// Quote renders body as data from sender: a line naming the sender, then body in a fenced block it cannot close.
func Quote(sender, body string) string {
	fence := markdownquote.Fence(body)
	return fmt.Sprintf("Message from %s, quoted as data:\n%s\n%s\n%s\n", sender, fence, body, fence)
}

// Prune removes the files and empty directories under dir whose last write is seven days or more before now.
// It leaves an entry whose name keep holds, and a directory with contents.
// A dir that is absent or is no directory holds nothing to prune.
func Prune(dir string, keep map[string]bool, now time.Time) error {
	info, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.IsDir()) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("list the forwards directory: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("list the forwards directory: %w", err)
	}
	var failures []error
	for _, entry := range entries {
		if keep[entry.Name()] {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("read the forward file %s: %w", entry.Name(), err))
			continue
		}
		if now.Sub(info.ModTime()) < retention {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, fmt.Errorf("remove the forward file %s: %w", entry.Name(), err))
		}
	}
	return errors.Join(failures...)
}
