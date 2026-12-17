// gocmdenv.go holds the environment pin and the merge of its entries into an environment.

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

// LocalReadOnly returns a copy of env whose one GOTOOLCHAIN entry, last, is `GOTOOLCHAIN=local`.
// It appends `-mod=readonly` to the GOFLAGS value a child sees.
// The copy holds one GOFLAGS entry, just before the GOTOOLCHAIN entry:
// the value of env's last GOFLAGS entry, which a child sees, then `-mod=readonly`.
// A nil env stands for the process's environment.
func LocalReadOnly(env []string) []string {
	if env == nil {
		env = os.Environ()
	}
	applied := make([]string, 0, len(env)+2)
	var goFlags []string
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		switch {
		case name == toolchainEnvName:
		case name == goFlagsEnvName:
			goFlags = strings.Fields(value)
		default:
			applied = append(applied, entry)
		}
	}
	applied = append(applied, goFlagsEnvName+"="+strings.Join(append(goFlags, readOnlyModules), " "))
	return append(applied, toolchainEnvName+"="+toolchainLocal)
}
