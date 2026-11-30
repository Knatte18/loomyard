// shortnamebinding.go owns the .lym-shortname record, a plain single-line file at the board root.
// It holds the repo's shortname, recorded once on weft:main beside .lym-warp.
// Like the warp binding, it is written to disk here but committed onto weft:main by the CLI layer through Bolt;
// this file spawns no git and never calls Bolt itself.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
)

// ReadShortname reads the recorded repo shortname from <boardDir>/.lym-shortname.
// It reports whether a usable one was found.
// A read error, or a value that is empty after trimming, reports not found.
// A value that fails the shortname grammar also reports not found and logs a named warning,
// so a damaged record reads as a hub with no shortname.
// `lym fabric shortname <shortname>` or `clone --shortname` records a new one over it.
func ReadShortname(boardDir string) (shortname string, found bool) {
	data, err := os.ReadFile(filepath.Join(boardDir, fabriclayout.ShortnameFileName))
	if err != nil {
		return "", false
	}
	return usableShortname(string(data), boardDir)
}

// usableShortname returns the trimmed raw value when it is a non-blank, valid shortname.
// A blank value reports not found; an invalid one reports not found and logs a warning.
// where names the record's location in that warning.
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

// WriteShortname writes shortname plus a trailing newline to <boardDir>/.lym-shortname, replacing any existing content.
// The caller commits the result onto weft:main through Bolt; this function only touches the working tree.
func WriteShortname(boardDir, shortname string) error {
	path := filepath.Join(boardDir, fabriclayout.ShortnameFileName)
	if err := os.WriteFile(path, []byte(shortname+"\n"), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
