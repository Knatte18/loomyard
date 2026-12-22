// tentrecords.go sends a tented process's writes of the records store's git to the host.
// They are the commits and pulls of its own pair's records worktree and of its hub's Bolt checkout.
// They go through the routes the lym binary installs.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// TentRecordsCommit is one commit of a tented session's own records worktree, which the host makes.
type TentRecordsCommit struct {
	// Pathspecs are the paths whose worktree content the commit takes, relative to the records worktree's root.
	Pathspecs []string
	Message   string
	// AllowEmpty lands the commit when the pathspecs change nothing.
	AllowEmpty bool
}

// TentHost holds the routes by which a tented process has the host write the records store's git for it.
// Each acts for the pair at own, the one the tent's worktree variable names.
type TentHost struct {
	// CommitRecords makes commit in the records worktree of own and answers the commit it landed, empty when it landed none.
	CommitRecords func(own *lymcwd.Location, commit TentRecordsCommit) (sha string, err error)
	// PullRecords fast-forwards the records worktree of own from its upstream.
	PullRecords func(own *lymcwd.Location) error
	// CommitBoard commits the worktree content of paths alone in the Bolt checkout of own's hub, under message.
	// It answers the commit it landed, empty when the paths change nothing.
	CommitBoard func(own *lymcwd.Location, message string, paths []string) (sha string, err error)
	// PullBoard brings the Bolt checkout of own's hub up to date with its upstream.
	// It answers the skip that left the board where it was, and its detail, both empty when it brought the board up to date.
	PullBoard func(own *lymcwd.Location) (skip fabriclayout.BoltSkip, detail string, err error)
}

var installedTentHost atomic.Pointer[TentHost]

// InstallTentHost stores routes as the process's routes to the host.
// It returns a function that reinstates the previous ones.
// A process that writes its own pair's records or its hub's board inside a tent needs them before the write.
func InstallTentHost(routes TentHost) (restore func()) {
	previous := installedTentHost.Swap(&routes)
	return func() { installedTentHost.Store(previous) }
}

// tentOwnPair answers the pair the tent's worktree variable names, when this process runs inside a tent.
// It answers nil with no error outside a tent, and inside one whose worktree variable is unset.
func tentOwnPair() (*lymcwd.Location, error) {
	worktree := os.Getenv(tenting.WorktreeEnv)
	if !fabriccore.HostRoutes(fabriccore.HostRouteFacts{InTent: tenting.Inside(), WorktreeSet: worktree != ""}) {
		return nil, nil
	}
	own, err := lymcwd.ResolveWorktree(worktree)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: resolve the tent's own worktree %s: %w", worktree, err)
	}
	return own, nil
}

// installedRoutes answers the process's routes to the host, and an error naming the lym binary when none are installed.
func installedRoutes() (*TentHost, error) {
	routes := installedTentHost.Load()
	if routes == nil {
		return nil, errors.New("fabricengine: this process installed no routes to the host, " +
			"so its write of the records store's git cannot reach the host; way forward: run the verb through the lym binary")
	}
	return routes, nil
}

// ownRecordsRoute answers the session's own pair and the routes to the host.
// It answers them when this process runs inside a tent and weftPath is the records worktree of that pair.
// own is nil, with no error, for every other process and records worktree, which the caller writes itself.
func ownRecordsRoute(weftPath string) (own *lymcwd.Location, routes *TentHost, err error) {
	own, err = tentOwnPair()
	if err != nil || own == nil {
		return nil, nil, err
	}
	// A resolved own pair means a tented process that is told its worktree.
	facts := fabriccore.HostRouteFacts{InTent: true, WorktreeSet: true, Path: weftPath, OwnDir: RecordsWorktree(own)}
	if !fabriccore.HostRoutes(facts) {
		return nil, nil, nil
	}
	routes, err = installedRoutes()
	return own, routes, err
}

// commitOwnRecordsOnHost has the host make commit in weftPath.
// It does so when this process runs inside a tent and weftPath is the records worktree of the session's own pair.
// routed is false, with nothing done, for every other process and records worktree, which the caller commits itself.
// A routed error is returned for the caller to return, never to commit in the tent's process instead.
func commitOwnRecordsOnHost(weftPath string, commit TentRecordsCommit) (sha string, routed bool, err error) {
	own, routes, err := ownRecordsRoute(weftPath)
	if err != nil {
		return "", true, err
	}
	if own == nil {
		return "", false, nil
	}
	sha, err = routes.CommitRecords(own, commit)
	return sha, true, err
}

// pullOwnRecordsOnHost has the host fast-forward weftPath from its upstream.
// It does so when this process runs inside a tent and weftPath is the records worktree of the session's own pair.
// routed is false, with nothing done, for every other process and records worktree, which the caller pulls itself.
func pullOwnRecordsOnHost(weftPath string) (routed bool, err error) {
	own, routes, err := ownRecordsRoute(weftPath)
	if err != nil {
		return true, err
	}
	if own == nil {
		return false, nil
	}
	return true, routes.PullRecords(own)
}

// tentBoard is the route by which a tented process has the host commit and pull its hub's Bolt checkout.
type tentBoard struct {
	own    *lymcwd.Location
	routes *TentHost
}

// tentBoardRoute answers the route to the host for boltPath.
// It answers one when this process runs inside a tent and boltPath is the Bolt checkout of the session's own hub.
// It answers nil, with no error, for every other process and checkout, which the caller writes itself.
func tentBoardRoute(boltPath string) (*tentBoard, error) {
	own, err := tentOwnPair()
	if err != nil || own == nil {
		return nil, err
	}
	facts := fabriccore.HostRouteFacts{InTent: true, WorktreeSet: true, Path: boltPath, OwnDir: fabriclayout.BoltDir(own.HubPath)}
	if !fabriccore.HostRoutes(facts) {
		return nil, nil
	}
	routes, err := installedRoutes()
	if err != nil {
		return nil, err
	}
	return &tentBoard{own: own, routes: routes}, nil
}

// commitBoardPaths commits the worktree content of paths alone under message:
// through route on the host, or in repo, the Bolt checkout, when route is nil.
// With no paths it commits nothing.
func commitBoardPaths(route *tentBoard, repo *gitrepo.Repo, message string, paths []string) (sha string, committed bool, err error) {
	if route == nil {
		return repo.StageAndCommit(message, fabriclayout.ScopedPathspec(".", paths))
	}
	if len(paths) == 0 {
		return "", false, nil
	}
	sha, err = route.routes.CommitBoard(route.own, message, paths)
	return sha, sha != "", err
}

// pull has the host bring the Bolt checkout up to date, holding the board's locks itself.
func (r *tentBoard) pull() (fabriclayout.BoltSkip, string, error) {
	return r.routes.PullBoard(r.own)
}
