// clonerules.go holds the rules of a clone's refusals and ways forward, and of what in a hub counts as work.
// It also holds the shortname and the anchor a clone takes.

package fabriccore

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// ignoredPathsNamed caps the ignored paths a refusal names for one store;
// the rest are counted.
const ignoredPathsNamed = 5

// CloneDiscardWorkFlag is the clone flag, without its dashes, that lets --reset remove a hub holding work origin lacks.
const CloneDiscardWorkFlag = "discard-work"

// earlierLayoutLockFiles names the lock files earlier layouts kept beside the files they guarded, in a checkout's tree.
// No current code writes them, yet an older hub still holds them, hidden by its git exclude.
var earlierLayoutLockFiles = []string{
	".gitrepo-push.lock",
	fabriclayout.BoardWriteLockFile,
	fabriclayout.BoardPushLockFile,
	"board.json.swaplock",
	"tasks.json.swaplock",
	"notes.json.swaplock",
	"generation-record.json.lock",
	"settle-record.json.lock",
	"settle-record.patch.lock",
}

// CloneResetCommand spells the clone opts asks for into the directory cwd, with --reset added.
// It adds --discard-work when opts carries it.
func CloneResetCommand(cwd string, opts fabriclayout.CloneOptions) string {
	words := []string{"lym", "fabric", "clone"}
	if opts.SingleRepo {
		words = append(words, "--single-repo")
	}
	if opts.Shortname != "" {
		words = append(words, "--shortname", opts.Shortname)
	}
	if opts.Subpath != "" {
		words = append(words, "--subpath", opts.Subpath)
	}
	if opts.ForceBootstrap {
		words = append(words, "--force-bootstrap")
	}
	words = append(words, opts.WeftURL)
	if opts.WarpURL != "" {
		words = append(words, opts.WarpURL)
	}
	words = append(words, "--into", cwd, "--reset")
	if opts.DiscardWork {
		words = append(words, "--"+CloneDiscardWorkFlag)
	}
	return strings.Join(words, " ")
}

// HubWork names the work in a hub that a replacement of the hub would lose and origin does not hold.
type HubWork struct {
	// InUse names the pair worktrees and unfinished teardowns that use the hub;
	// no flag lets --reset remove them.
	InUse []string
	// Stores names the work the hub's stores hold, which a clone that discards work removes.
	Stores []string
	// Unrecognized is whether the directory holds neither a board nor a records checkout, so --reset refuses to remove it.
	Unrecognized bool
}

// All returns every item of the work, the hub's uses first.
func (w HubWork) All() []string {
	return append(append([]string{}, w.InUse...), w.Stores...)
}

// HubWorkWayForward spells the way forward of a refused clone into a hub that holds work.
// A hub a pair or a teardown uses keeps its work by landing or removing it, or by moving the hub aside.
// Work only in the hub's stores is kept by pushing, committing or removing it, or by moving the hub aside.
// It is lost to the clone opts asks for into cwd, with --reset and the discard flag.
// moveAside spells the move of the hub out of the clone's way.
func HubWorkWayForward(cwd, moveAside string, opts fabriclayout.CloneOptions, work HubWork) string {
	if len(work.InUse) > 0 {
		return "land or remove that work, or " + moveAside
	}
	opts.DiscardWork = true
	return fmt.Sprintf("push or commit that work, or remove it yourself; or %s; or replace the hub and lose that work with `%s`",
		moveAside, CloneResetCommand(cwd, opts))
}

// ExistingHubRefusal refuses a clone into hubPath, which already exists and whose work was read.
// A completed hub is whole: its way forward is working in it, or moving it aside.
// Any other hub is what a stopped clone left.
// One stopped before a board or records checkout stood is unrecognized, and its way forward is moving it aside.
// Any later one's way forward is the same clone with --reset, unless it holds work origin lacks;
// then the refusal names that work and the ways to keep it.
func ExistingHubRefusal(cwd, hubPath, moveAside string, opts fabriclayout.CloneOptions, completed bool, work HubWork) *Refusal {
	if completed {
		return &Refusal{
			Reason:     fmt.Sprintf("hub already exists at %s and is whole", hubPath),
			WayForward: "way forward: work in it, or " + moveAside,
		}
	}
	if work.Unrecognized {
		return &Refusal{
			Reason:     fmt.Sprintf("hub already exists at %s and holds neither a board nor a records checkout", hubPath),
			WayForward: "way forward: " + moveAside,
		}
	}
	if lost := work.All(); len(lost) > 0 {
		return &Refusal{
			Reason:     fmt.Sprintf("hub already exists at %s and holds work origin lacks: %s", hubPath, strings.Join(lost, "; ")),
			WayForward: "way forward: " + HubWorkWayForward(cwd, moveAside, opts, work),
		}
	}
	return &Refusal{
		Reason:     fmt.Sprintf("hub already exists at %s", hubPath),
		WayForward: fmt.Sprintf("way forward: replace it with `%s`", CloneResetCommand(cwd, opts)),
	}
}

// NamedIgnoredWork names the ignored paths of the checkout at dir, a few by name and the rest by count.
func NamedIgnoredWork(dir string, ignored []string) string {
	named := ignored[:min(len(ignored), ignoredPathsNamed)]
	item := fmt.Sprintf("ignored files in %s: %s", dir, strings.Join(named, ", "))
	if more := len(ignored) - len(named); more > 0 {
		item += fmt.Sprintf(" and %d more", more)
	}
	return item
}

// IsEarlierLayoutLockFile reports whether the ignored path entry is a file named as a lock file an earlier layout left.
// entry is slash-separated,
// and a directory, which ends in a slash, is none.
func IsEarlierLayoutLockFile(entry string) bool {
	return !strings.HasSuffix(entry, "/") && slices.Contains(earlierLayoutLockFiles, path.Base(entry))
}

// IgnoredPathIsWork reports whether the ignored path entry of a checkout may hold work, judged by its name.
// A never-tracked cache directory, a records lock directory and a path in written are lym's own.
// With mayHoldEarlierLocks so is a lock file an earlier layout left;
// a directory of such a name is none.
// entry is slash-separated,
// and a directory ends in a slash.
func IgnoredPathIsWork(entry string, written []string, mayHoldEarlierLocks bool) bool {
	trimmed := strings.TrimSuffix(entry, "/")
	if mayHoldEarlierLocks && IsEarlierLayoutLockFile(entry) {
		return false
	}
	for _, segment := range strings.Split(trimmed, "/") {
		if segment == fabriclayout.RecordsLockDirName || slices.Contains(fabriclayout.StructuralNeverCommittedDirs(), segment) {
			return false
		}
	}
	return !slices.ContainsFunc(written, func(own string) bool {
		return trimmed == own || strings.HasPrefix(trimmed, own+"/")
	})
}

// ResolveShortname decides the repo shortname a clone takes from the record and the supplied value.
// recorded and found are the record at the probed weft,
// and supplied is a valid --shortname value or empty.
// freshBind is true when the weft carries neither the warp binding nor the anchor marker.
// It returns the effective shortname and whether the caller must write a new record.
// It also returns a warning for a bound weft that has no shortname, and a refusal of the request.
func ResolveShortname(recorded string, found bool, supplied string, freshBind bool) (effective string, writeRecord bool, warning string, refusal *Refusal) {
	switch {
	case found && (supplied == "" || supplied == recorded):
		return recorded, false, "", nil
	case found:
		return "", false, "", &Refusal{
			Reason:     fmt.Sprintf("this repo's recorded shortname is %q, not %q", recorded, supplied),
			WayForward: fmt.Sprintf("refusing to change it (`lym fabric shortname` cannot change a recorded shortname either) — drop --shortname, or pass --shortname %s", recorded),
		}
	case supplied != "":
		return supplied, true, "", nil
	case freshBind:
		return "", false, "", &Refusal{Reason: "a fresh clone needs the repo's shortname: pass --shortname <shortname>, 2-6 characters matching [a-z][a-z0-9]{1,5}, e.g. lym fabric clone --shortname lx <records-url> <project-url>"}
	}
	return "", false, "the records repository holds no repo shortname, so no strand can be named until one is set; way forward: run `lym fabric shortname <shortname>` in the hub", nil
}

// takenShortnameRefusal refuses a supplied shortname that the hubs at paths have recorded.
func takenShortnameRefusal(shortname string, paths []string) *Refusal {
	return &Refusal{
		Reason: fmt.Sprintf("the shortname %q is taken on this machine by %s", shortname, strings.Join(paths, ", ")),
		WayForward: fmt.Sprintf("way forward: pass another --shortname; when the project's records already hold %q, leave --shortname out",
			shortname),
	}
}

// sharedShortnameWarning warns that the shortname the records hold is also that of the hubs at paths.
func sharedShortnameWarning(shortname string, paths []string) string {
	return fmt.Sprintf("the records hold the shortname %q, which is also that of %s; mail between machines and the hub view "+
		"refuse a shortname that several hubs on this machine have, and hubs that also share an origin share one farm connection; "+
		"way forward: keep one of the hubs and delete or move the directory of each other", shortname, strings.Join(paths, ", "))
}

// AdoptRecordedAnchor refuses a requested subpath that disagrees with the anchor the weft records, nil when it does not.
// source names where the marker was read, for the text.
// An explicit request is never silently re-anchored, "." included.
func AdoptRecordedAnchor(recorded, source, requested string, requestedExplicitly bool) *Refusal {
	if !requestedExplicitly || requested == recorded {
		return nil
	}
	return &Refusal{Reason: fmt.Sprintf("requested --subpath %q does not match the recorded anchor %q for this hub", requested, recorded)}
}

// SubpathBeforeReset refuses an explicit subpath that the clone would refuse, nil when it would not.
// With an anchor marker found, the subpath must match the recorded anchor, read from source.
// With none, warpHasDir must say that the subpath names a directory of the code checkout.
func SubpathBeforeReset(markerFound bool, recorded, source, requested string, warpHasDir bool) *Refusal {
	if markerFound {
		return AdoptRecordedAnchor(recorded, source, requested, true)
	}
	if warpHasDir {
		return nil
	}
	return &Refusal{Reason: fmt.Sprintf("subpath %q does not exist as a directory in the cloned project repository", requested)}
}
