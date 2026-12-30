// farmzone.go gives a farm run the time zone of the machine it is called from.

package gatecli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// timeZoneEnv is the variable that a program takes its time zone from.
const timeZoneEnv = "TZ"

// timeZoneName returns the name of a machine's time zone, such as `Europe/Oslo`, and "" when neither file tells it.
// localtime is the link to the zone's file in the zone database, and named the text file that holds the name.
func timeZoneName(localtime, named string) string {
	if target, err := os.Readlink(localtime); err == nil {
		if _, zone, found := strings.Cut(filepath.ToSlash(target), "zoneinfo/"); found {
			return zone
		}
	}
	data, err := os.ReadFile(named)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// localZoneFile is the file of a machine's own time zone, which a TZ entry may name, after a `:` or without one.
const localZoneFile = "/etc/localtime"

// withTimeZone returns env with an entry that sets the time zone to zone.
// An entry of env that sets one stands, unless it names the file of the machine's own zone.
// env is returned as it is when zone is empty.
func withTimeZone(env []string, zone string) []string {
	if zone == "" {
		return env
	}
	at := slices.IndexFunc(env, func(entry string) bool { return strings.HasPrefix(entry, timeZoneEnv+"=") })
	if at < 0 {
		return append(env, timeZoneEnv+"="+zone)
	}
	if strings.TrimPrefix(strings.TrimPrefix(env[at], timeZoneEnv+"="), ":") != localZoneFile {
		return env
	}
	named := slices.Clone(env)
	named[at] = timeZoneEnv + "=" + zone
	return named
}
