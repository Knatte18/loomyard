// gocmdenv.go holds the two environment pins and the merge of their entries into an environment.

package gocmdenv

import (
	"os"
	"strings"
)

// The variables the pins set, and the values they set.
const (
	toolchainEnvName = "GOTOOLCHAIN"
	toolchainLocal   = "local"
	goFlagsEnvName   = "GOFLAGS"
	readOnlyModules  = "-mod=readonly"
)

// Local returns a copy of env whose one GOTOOLCHAIN entry, last, is `GOTOOLCHAIN=local`.
// A nil env stands for the process's environment.
func Local(env []string) []string {
	return pinned(env, false)
}

// LocalReadOnly returns Local of env with `-mod=readonly` appended to the GOFLAGS value a child sees.
// The copy holds one GOFLAGS entry, just before the GOTOOLCHAIN entry:
// the value of env's last GOFLAGS entry, which a child sees, then `-mod=readonly`.
// A nil env stands for the process's environment.
func LocalReadOnly(env []string) []string {
	return pinned(env, true)
}

// pinned returns a copy of env, or of the process's environment when env is nil, with the pins applied.
// readOnly adds the GOFLAGS pin to the GOTOOLCHAIN one.
func pinned(env []string, readOnly bool) []string {
	if env == nil {
		env = os.Environ()
	}
	applied := make([]string, 0, len(env)+2)
	var goFlags []string
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		switch {
		case name == toolchainEnvName:
		case readOnly && name == goFlagsEnvName:
			goFlags = strings.Fields(value)
		default:
			applied = append(applied, entry)
		}
	}
	if readOnly {
		applied = append(applied, goFlagsEnvName+"="+strings.Join(append(goFlags, readOnlyModules), " "))
	}
	return append(applied, toolchainEnvName+"="+toolchainLocal)
}
