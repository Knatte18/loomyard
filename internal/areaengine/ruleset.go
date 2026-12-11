// ruleset.go is the pure core of an area's rules: lym's whole grant list for one hub's area, as the rules tenter applies.

package areaengine

import (
	"slices"

	"github.com/Knatte18/tenter/tenter"
)

// The sources a rule of an area's ruleset is labelled with: lym's geometry, a row of the area file, or a path grant.
const (
	// SourceDerived labels a rule lym derives from its own geometry.
	SourceDerived = "derived"
	// SourceFile labels a rule a row of the area file adds.
	SourceFile = "file"
	// SourceGrant labels a rule a path grant of the grant list adds.
	SourceGrant = "grant"
)

// The device files every area reaches: the sink, the pseudo-terminals and their multiplexer.
const (
	devNull = "/dev/null"
	devPts  = "/dev/pts"
	devPtmx = "/dev/ptmx"
)

// systemReadDirs are the directories every area may read.
var systemReadDirs = []string{"/proc", "/sys", "/dev", "/run"}

// The access names of the rules lym derives and of the area file's rows.
var (
	readAccess    = []string{grantRead}
	execAccess    = []string{grantExec}
	connectAccess = []string{grantConnect}
	// writeExecAccess writes and executes files, which the hub's own builds and tools need.
	writeExecAccess = []string{grantWrite, grantExec}
	// deviceAccess reads, writes and sends device requests to a terminal or the sink.
	deviceAccess = []string{grantRead, grantWrite, grantIoctl}
)

// Ruleset answers lym's whole grant list for the area of geom and file, as tenter's rules, in a fixed order.
// tenter grants nothing of its own, so the rules are everything the area reaches.
// They are the system directories, lym's derived paths, the area file's rows, the terminal devices and the path grants.
// Only four kinds of rule grant connect:
// the supervisor's socket, the ssh agent's socket, each connect row and each path grant that names connect.
// Nothing derived grants write on /tmp, $HOME, ~/.config or the host's Go caches.
// A path the geometry leaves empty gets no rule.
func Ruleset(geom Geometry, file File) []tenter.Rule {
	builder := rulesBuilder{files: geom.Files}
	for _, dir := range systemReadDirs {
		builder.add(dir, readAccess, SourceDerived, true)
	}
	for _, dir := range []string{geom.HubDir, geom.TokenDir, geom.SlackDir, geom.StrandIdentityDir} {
		builder.add(dir, readAccess, SourceDerived, true)
	}
	for _, path := range file.Read {
		builder.addFileRow(path, readAccess)
	}
	for _, path := range file.Exec {
		builder.addFileRow(path, execAccess)
	}
	for _, dir := range []string{geom.HubRoot, geom.AreaRoot, geom.GoBuildCache, geom.GoModCache, geom.ClaudeAccountsDir} {
		builder.add(dir, writeExecAccess, SourceDerived, true)
	}
	for _, path := range file.Write {
		builder.addFileRow(path, writeExecAccess)
	}
	// The hub's creel daemon makes its socket in the directory and removes a stale one.
	builder.add(geom.HubCreelDir, []string{grantWrite}, SourceDerived, true)
	builder.add(devNull, deviceAccess, SourceDerived, false)
	builder.add(devPts, deviceAccess, SourceDerived, true)
	builder.add(devPtmx, []string{grantWrite, grantIoctl}, SourceDerived, false)
	builder.add(geom.SupervisorSocket, connectAccess, SourceDerived, false)
	builder.add(geom.SSHAgentSocket, connectAccess, SourceDerived, false)
	for _, path := range file.Connect {
		builder.addFileRow(path, connectAccess)
	}
	for _, grant := range geom.Grants {
		builder.add(grant.Path, grant.Access, SourceGrant, grant.Dir)
	}
	return tenter.RulesFromPathGrants(builder.grants)
}

// AttachRuleset answers the rules an attach client restricts itself with:
// the area's rules hubRules, and connect on tmuxSocketDir, the directory of the hub's tmux socket.
// The client's restriction stands beside the area's, not inside it.
// So the server's socket, made inside the area's restriction, is one the client reaches only through that grant.
func AttachRuleset(hubRules []tenter.Rule, tmuxSocketDir string) []tenter.Rule {
	builder := rulesBuilder{}
	builder.add(tmuxSocketDir, connectAccess, SourceDerived, true)
	return append(slices.Clone(hubRules), tenter.RulesFromPathGrants(builder.grants)...)
}

// rulesBuilder collects the resolved path grants a ruleset is built from.
type rulesBuilder struct {
	// files lists the area file's rows that are single files on disk, never directories.
	files  []string
	grants []tenter.PathGrant
}

// add appends a grant of the access names access on path, labelled source, and none for an empty path.
func (b *rulesBuilder) add(path string, access []string, source string, dir bool) {
	if path == "" {
		return
	}
	b.grants = append(b.grants, tenter.PathGrant{Name: source, Path: path, Named: path, Access: tenter.GrantAccess(access), Dir: dir})
}

// addFileRow appends a grant for a row of the area file, a directory unless the geometry lists it as a file.
func (b *rulesBuilder) addFileRow(path string, access []string) {
	b.add(path, access, SourceFile, !slices.Contains(b.files, path))
}
