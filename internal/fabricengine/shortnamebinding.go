// shortnamebinding.go owns the .lym-shortname record, a plain single-line file at the board root.
// The record is written to disk here but committed onto weft:main elsewhere; this file spawns no git.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
)

// ReadShortname reads the recorded repo shortname from <boardDir>/.lym-shortname.
// A read error, a blank value or one that fails the shortname grammar reports not found.
// The last also logs a warning, so a damaged record reads as a hub with no shortname.
func ReadShortname(boardDir string) (shortname string, found bool) {
	data, err := os.ReadFile(filepath.Join(boardDir, fabriclayout.ShortnameFileName))
	if err != nil {
		return "", false
	}
	return usableShortname(string(data), boardDir)
}

// usableShortname returns the trimmed raw value when it is a non-blank, valid shortname; where names it in the warning.
func usableShortname(raw, where string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	if err := agentname.ValidateShortname(trimmed); err != nil {
		logger.Warn("fabricengine: recorded repo shortname is invalid; treating the hub as having no shortname", "file", fabriclayout.ShortnameFileName, "where", where, "value", trimmed, "error", err)
		return "", false
	}
	return trimmed, true
}

// WriteShortname writes shortname to <boardDir>/.lym-shortname, atomically replacing any existing file.
// It only touches the working tree and leaves the result uncommitted.
func WriteShortname(boardDir, shortname string) error {
	path := filepath.Join(boardDir, fabriclayout.ShortnameFileName)
	if err := fsx.AtomicWriteInExistingDir(path, []byte(shortname+"\n"), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
