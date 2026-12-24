// resolve.go resolves which lym binary to run, dev (.dev-bin) or prod (PATH), and builds a child process's PATH.
// Look "lym" up on PATH nowhere else in package main, so that the dev/prod distinction stays in one place.

package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/Knatte18/loomyard/tools/internal/devbin"
)

// Source labels naming which binary was resolved.
const (
	// sourceDev marks a binary resolved from the derived .dev-bin directory.
	sourceDev = "dev"
	// sourceProd marks a binary resolved from the operator's PATH.
	sourceProd = "prod"
)

// devBinPath is a testability seam that derives the dev binary path.
var devBinPath = devbin.BinPath

// resolveLym picks the lym binary to run: the derived .dev-bin binary if it exists, otherwise the PATH lookup of "lym".
func resolveLym() (path string, source string, err error) {
	// devBinPath only derives a path and does not guarantee the file exists.
	// Stat it, so a repo checked out without a dev build falls through to prod rather than a dangling path.
	if devPath, derivErr := devBinPath(); derivErr == nil {
		if _, statErr := os.Stat(devPath); statErr == nil {
			return devPath, sourceDev, nil
		}
	}

	prodPath, lookErr := lookPath("lym")
	if lookErr != nil {
		return "", "", fmt.Errorf(
			"lym not found on PATH -- deploy the binary (or run deploy-dev) before running the suite: %w",
			lookErr,
		)
	}
	return prodPath, sourceProd, nil
}

// prependPath returns a copy of environ with dir prepended to the PATH entry's value.
// When dir is empty, environ is returned unchanged.
func prependPath(dir string, environ []string) []string {
	if dir == "" {
		return environ
	}

	result := make([]string, len(environ))
	copy(result, environ)

	for i, entry := range result {
		key, value, found := splitEnvEntry(entry)
		if !found || !strings.EqualFold(key, "PATH") {
			continue
		}
		result[i] = key + "=" + dir + string(os.PathListSeparator) + value
		return result
	}

	// No PATH entry (matched case-insensitively) was found;
	// add one so the child process still sees dir on its search path.
	return append(result, "PATH="+dir)
}

// splitEnvEntry splits a "KEY=VALUE" entry into key and value.
// found reports whether an "=" separator was present.
func splitEnvEntry(entry string) (key, value string, found bool) {
	idx := strings.IndexByte(entry, '=')
	if idx < 0 {
		return "", "", false
	}
	return entry[:idx], entry[idx+1:], true
}
