// channelname.go names the Slack channel of each orch, and the dated name a retired channel takes before its archive.

package slackengine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const (
	// maxChannelNameLength is the longest channel name Slack accepts.
	maxChannelNameLength = 80
	// channelNameHashLength is how many hex digits of the name's SHA-256 a cut name ends in.
	channelNameHashLength = 6
	// channelNameSeparator joins the parts of a channel name; Slack allows no colon in one.
	channelNameSeparator = "-"
	// archivedDateLayout is the layout of the date a retired channel's name carries.
	archivedDateLayout = "2006-01-02"
)

// ChannelName returns the name of an orch's channel, lower-cased,
// in the form `<machine>-<shortname>-<project handle>-<project slug>`.
// projectHandle and projectSlug name the project the orch runs: the root project for the hub's own orch,
// and the beam's project for a beam's.
// After lower-casing, each character other than `a` to `z`, `0` to `9`, `-` or `_` becomes `-`.
// An empty part is left out.
// A name over 80 characters is cut to 80 and ends in a hash of the whole name.
func ChannelName(machine, shortname, projectHandle, projectSlug string) string {
	var parts []string
	for _, part := range []string{machine, shortname, projectHandle, projectSlug} {
		if part != "" {
			parts = append(parts, slackNamePart(part))
		}
	}
	return fitName(strings.Join(parts, channelNameSeparator))
}

// slackNamePart lower-cases part and turns each character a Slack channel name does not allow into `-`.
func slackNamePart(part string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, strings.ToLower(part))
}

// ArchivedName returns the name a retired channel takes before it is archived.
// It is name with the UTC date of day, and with `-<n>` after the date for n of 2 and on.
// A result over Slack's limit of 80 characters is cut and ends in a hash of the whole name.
func ArchivedName(name string, day time.Time, n int) string {
	dated := name + "-" + day.UTC().Format(archivedDateLayout)
	if n >= 2 {
		dated = fmt.Sprintf("%s-%d", dated, n)
	}
	return fitName(dated)
}

// fitName returns name unchanged when it fits Slack's length limit.
// Otherwise the result is 80 characters: the leading characters,
// then `-` and six hex digits of the SHA-256 of the whole name.
// Two long names that share a prefix stay apart.
func fitName(name string) string {
	if len(name) <= maxChannelNameLength {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	hash := hex.EncodeToString(sum[:])[:channelNameHashLength]
	return name[:maxChannelNameLength-channelNameHashLength-1] + "-" + hash
}
