// promote.go declares the promote subcommand: it copies a live board-copy edit back into contracts/stencils/<family>/.
// It strips the stamp line, because that source tree is the seed and carries no stamp of its own.
// It writes only into the worktree's source tree, never commits or pushes: porting an edit and landing it are separate.

package stencilcli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// newPromoteCmd builds the promote subcommand.
// loc returns the *lymcwd.Location the subcommand runs in.
func newPromoteCmd(loc func() *lymcwd.Location) *cobra.Command {
	return &cobra.Command{
		Use:         "promote <name>",
		Short:       "copy a board-copy edit back into this worktree's contracts/stencils/ source tree",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to keep a prompt edit tried on the board, by taking it into the source to be landed.
It overwrites the source file, without the stamp line, and commits nothing.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			l := loc()
			out := cmd.OutOrStdout()

			if len(args) != 1 {
				clihelp.SetExit(cmd.Context(), output.Err(out, "usage: lym stencil promote <name>"))
				return nil
			}
			name := args[0]

			if _, known := stencils.Registry().Default(name); !known {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("stencil: unknown stencil %q", name)))
				return nil
			}

			sourceDir := resolveSourceDir(l)
			if sourceDir == "" {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf(
					"stencil: no contracts/stencils/ source tree present at %s", filepath.Join(l.WorktreePath(), "contracts", "stencils"))))
				return nil
			}

			stencilsDir := fabriclayout.StencilsDir(l.HubPath)
			boardPath := stencilstore.Path(stencilsDir, name)
			boardContent, err := os.ReadFile(boardPath)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("stencil: read board copy %s: %v", boardPath, err)))
				return nil
			}

			targetPath := filepath.Join(sourceDir, filepath.FromSlash(stencilstore.RelPath(name)))
			if _, err := os.Stat(targetPath); err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf(
					"stencil: no source file %s for %q in this worktree's contracts/stencils/ tree", targetPath, name)))
				return nil
			}
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("stencil: create parent directory for %s: %v", targetPath, err)))
				return nil
			}
			if err := os.WriteFile(targetPath, stripStampLine(boardContent), 0o644); err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("stencil: write %s: %v", targetPath, err)))
				return nil
			}

			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{
				"name": name,
				"path": targetPath,
			}))
			return nil
		},
	}
}

// stripStampLine returns content without the "lym-stencil: sha256=..." line of its leading `<!-- ... -->` banner.
// Every other line of that banner and the entire body stay byte-identical,
// because the banner holds human-facing documentation that the source file is meant to keep.
// content with no leading banner, or a banner carrying no stamp line, is returned unchanged.
// When the stamp was the banner's only content, the whole banner is dropped along with the blank line after it.
func stripStampLine(content []byte) []byte {
	s := string(content)
	trimmed := strings.TrimLeft(s, " \t\r\n")
	if !strings.HasPrefix(trimmed, "<!--") {
		return content
	}
	leadWS := len(s) - len(trimmed)
	closeIdx := strings.Index(trimmed, "-->")
	if closeIdx == -1 {
		return content
	}
	end := leadWS + closeIdx + len("-->")

	stampKeyText := strings.TrimPrefix(stencilstore.StampPrefix, "<!-- ")
	inner := s[leadWS+len("<!--") : leadWS+closeIdx]
	if !strings.Contains(inner, stampKeyText) {
		return content
	}

	lines := strings.Split(inner, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.Contains(line, stampKeyText) {
			continue
		}
		kept = append(kept, line)
	}

	if strings.TrimSpace(strings.Join(kept, "\n")) == "" {
		afterBanner := s[end:]
		afterBanner = strings.TrimPrefix(afterBanner, "\r\n")
		afterBanner = strings.TrimPrefix(afterBanner, "\n")
		return []byte(s[:leadWS] + afterBanner)
	}

	newBanner := "<!--" + strings.TrimRight(strings.Join(kept, "\n"), " \t") + " -->"
	return []byte(s[:leadWS] + newBanner + s[end:])
}
