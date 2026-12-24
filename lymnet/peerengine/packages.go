// packages.go reads the dpkg status file to find which OS packages a machine lacks.

package peerengine

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// MissingPackages returns the names among named that the dpkg status file at dpkgStatus holds no installed package for.
// A name is held when an installed package has it or provides it.
// The names come back in the order they were named, each once.
func MissingPackages(dpkgStatus string, named []string) ([]string, error) {
	data, err := os.ReadFile(dpkgStatus)
	if err != nil {
		return nil, fmt.Errorf("read the dpkg status: %w", err)
	}
	held := map[string]bool{}
	name, status, provides := "", "", ""
	// A stanza ends at a blank line;
	// its Status field's last word is the package's state.
	flush := func() {
		if fields := strings.Fields(status); name != "" && len(fields) == 3 && fields[2] == "installed" {
			held[name] = true
			for entry := range strings.SplitSeq(provides, ",") {
				if names := strings.Fields(entry); len(names) > 0 {
					held[strings.SplitN(names[0], ":", 2)[0]] = true
				}
			}
		}
		name, status, provides = "", "", ""
	}
	for line := range strings.Lines(string(data)) {
		line = strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if value, found := strings.CutPrefix(line, "Package:"); found {
			name = strings.TrimSpace(value)
		} else if value, found := strings.CutPrefix(line, "Status:"); found {
			status = value
		} else if value, found := strings.CutPrefix(line, "Provides:"); found {
			provides = value
		}
	}
	flush()

	var missing []string
	for _, wanted := range named {
		if !held[wanted] && !slices.Contains(missing, wanted) {
			missing = append(missing, wanted)
		}
	}
	return missing, nil
}
