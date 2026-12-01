// finalenv.go holds the override set an attempt applies last to the environment of its build and its commands.

package gaterun

import "strings"

// goFlagsEnvName is the variable whose flags every go command of a child adds to its own.
const goFlagsEnvName = "GOFLAGS"

// FinalEnv is the last say over the environment of an attempt's build and commands.
// It applies after the tier's env and the test cache flag the gate opens GOFLAGS with,
// so no entry of theirs undoes it.
type FinalEnv struct {
	// Set holds entries that replace every entry of the same name.
	Set []string
	// Unset names variables removed from the environment.
	Unset []string
	// GoFlags are appended to the GOFLAGS value a child sees.
	GoFlags []string
}

// Apply returns a copy of env with the override set applied.
// The copy holds env's entries but those Set or Unset name, in their order.
// With GoFlags it then holds one GOFLAGS entry: the value of env's last GOFLAGS entry, which a child sees, then GoFlags.
// The entries of Set come last.
func (f FinalEnv) Apply(env []string) []string {
	dropped := map[string]bool{}
	for _, entry := range f.Set {
		name, _, _ := strings.Cut(entry, "=")
		dropped[name] = true
	}
	for _, name := range f.Unset {
		dropped[name] = true
	}
	if len(f.GoFlags) > 0 {
		dropped[goFlagsEnvName] = true
	}
	applied := make([]string, 0, len(env)+len(f.Set)+1)
	var goFlags []string
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		if name == goFlagsEnvName {
			goFlags = strings.Fields(value)
		}
		if !dropped[name] {
			applied = append(applied, entry)
		}
	}
	if len(f.GoFlags) > 0 {
		applied = append(applied, goFlagsEnvName+"="+strings.Join(append(goFlags, f.GoFlags...), " "))
	}
	return append(applied, f.Set...)
}
