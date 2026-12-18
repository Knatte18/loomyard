// notify.go sends a notice to an orch as creel mail.
// Each Notify function differs in which orch it reaches from a location,
// and the lookups here resolve the orch strand that mail addresses.
// A walk up a beam chain keeps a notice at the worktree it starts at while reed holds that orch's strand, live or not.
// Otherwise, as for a stopped orch, it passes the notice to the nearest live orch above, else the prime's.
// A notice about a run reaches the autonomy module of the run's dobby instead while the module tends the run's posts.
// The orch it would have reached is recorded as the post's fallback.

package orchcli

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchroute"
)

// DobbyProgram is the program name a dobby signs its notices with, scoped to its beam's slug.
const DobbyProgram = "DOBBY"

// notifyPoster is the one creel call a notice makes: leaving a body as mail for a receiver, carrying tags.
type notifyPoster interface {
	PostTagged(receiver, body string, tags creelengine.PostTags) (int64, error)
}

// notifyClients holds the functions that build the creel clients a notice posts through.
// One signs as a strand, and the other as the program.
type notifyClients struct {
	strand  func(strandClaim string) (notifyPoster, error)
	program func() (notifyPoster, error)
}

// NotifyPrime sends line as creel mail to the orch strand of the prime of the hub that location's worktree belongs to.
// It is signed as program, and it reports whether the notice was posted.
// A prime with no orch strand recorded is not an error: the notice is logged and nothing is posted.
// A refusal or failure comes back as an error carrying the full line, and the notice is not retried.
func NotifyPrime(location *lymcwd.Location, program, line string) (posted bool, err error) {
	return postNotice(location, "", program, line, creelengine.PostTags{}, func() (string, bool, error) { return PrimeOrchStrand(location) })
}

// NotifyParent sends line as creel mail to the orch a walk from the pair's parent reaches.
// It is signed as program, and it reports whether the notice was posted.
// The mail is tagged with the pair's slug as its run, so the pair's teardown drops it while it is unread.
// The destination is resolved at each call.
// It is the parent's orch while reed holds its strand, else the nearest live orch above, else the prime's.
// A destination with no orch strand recorded is not an error: the notice is logged and nothing is posted.
// A refusal or failure comes back as an error carrying the full line, and the notice is not retried.
func NotifyParent(pair *lymcwd.Location, program, line string) (posted bool, err error) {
	tags := creelengine.PostTags{Run: pair.WorktreeName}
	return postNotice(pair, "", program, line, tags, func() (string, bool, error) { return parentOrchStrand(pair, OrchLive) })
}

// NotifyFrom sends line as creel mail to the orch a walk up the beam chain from the worktree from reaches.
// It is signed as program, and it reports whether the notice was posted.
// It serves a notice of a run whose pair is absent, which the run's beam worktree stands in for.
// The mail is tagged with run, which is empty for a notice about no run.
func NotifyFrom(from *lymcwd.Location, run, program, line string) (posted bool, err error) {
	return postNotice(from, "", program, line, creelengine.PostTags{Run: run}, func() (string, bool, error) { return nearestOrchStrand(from, OrchLive) })
}

// NotifyFromScoped sends line as creel mail to the orch a walk up the beam chain from the worktree from reaches.
// It is signed as program scoped to slug, as "<shortname>:<slug>:<NAME>", and it reports whether the notice was posted.
func NotifyFromScoped(from *lymcwd.Location, slug, program, line string) (posted bool, err error) {
	return postNotice(from, slug, program, line, creelengine.PostTags{}, func() (string, bool, error) { return nearestOrchStrand(from, OrchLive) })
}

// NotifyRunFrom sends line as creel mail carrying tags to the orch a walk from the worktree from reaches.
// It is signed as program scoped to slug, the unscoped program for an empty slug,
// and it reports whether the notice was posted.
// It serves a notice about one run: its run tag lets the run's teardown drop it unread,
// and its topic lets a newer notice of the same topic replace it unread.
func NotifyRunFrom(from *lymcwd.Location, slug, program string, tags creelengine.PostTags, line string) (posted bool, err error) {
	return postNotice(from, slug, program, line, tags, func() (string, bool, error) { return nearestOrchStrand(from, OrchLive) })
}

// NotifyParentHalt sends line, stamped with the pair's autonomy, as creel mail.
// It goes to the orch a walk from the pair's parent reaches.
// It serves a run's halt notices, and routes, tags and signs as NotifyParent does.
// The stamp is the autonomy the pair reads when the notice is built,
// so the orch the notice reaches handles it under the run's value, never its own worktree's.
func NotifyParentHalt(pair *lymcwd.Location, program, line string) (posted bool, err error) {
	return NotifyParent(pair, program, WithRunAutonomy(pair, pair.WorktreeName, line))
}

// NotifyRunFromHalt sends line, stamped with the autonomy of the run slug, as creel mail carrying tags.
// It goes to the orch a walk up the beam chain from the worktree from reaches.
// It serves a run's halt notices for a run whose pair is absent, and routes and tags as NotifyRunFrom does.
// It is signed as the unscoped program: slug names the run whose autonomy stamps the line, never a scope of the signer.
func NotifyRunFromHalt(from *lymcwd.Location, slug, program string, tags creelengine.PostTags, line string) (posted bool, err error) {
	return NotifyRunFrom(from, "", program, tags, WithRunAutonomy(from, slug, line))
}

// WithRunAutonomy returns line stamped with the autonomy level the worktree slug reads at the call.
// It stamps a notice a caller posts through NotifyRunFrom with its own signer scope.
func WithRunAutonomy(location *lymcwd.Location, slug, line string) string {
	return StampAutonomy(line, hubgeom.Autonomy(location, slug))
}

// StampAutonomy returns line followed by "; autonomy: " and level: off, halts or full.
// The orch a halt notice reaches handles the halt under the level its stamp names.
func StampAutonomy(line string, level dobbyengine.AutonomyLevel) string {
	return line + autonomyengine.StampSeparator + string(level)
}

// NotifyAsker sends line as creel mail to the orch the agents of location reach as their parent.
// It is signed as program, and it reports whether the notice was posted.
// It serves a hold notice, tagged with run, which is empty for a notice about no run.
// The walk up the beam chain starts at the pair's recorded parent when location is a pair.
// Otherwise, for a beam or the prime, it starts at location itself.
// A destination with no orch strand recorded is not an error: the notice is logged and nothing is posted.
// A refusal or failure comes back as an error carrying the full line, and the notice is not retried.
func NotifyAsker(location *lymcwd.Location, run, program, line string) (posted bool, err error) {
	return postNotice(location, "", program, line, creelengine.PostTags{Run: run}, func() (string, bool, error) { return askerOrchStrand(location, OrchLive) })
}

// NotifyAskerHalt sends line, stamped with the autonomy of the worktree of location, as creel mail carrying tags.
// It goes to the orch the agents of location reach as their parent, and is signed as program.
// It serves a notice about a session of location that stopped, and reports whether it was posted.
// The walk up the beam chain starts at the pair's recorded parent when location is a pair.
// Otherwise, for a beam or the prime, it starts at location itself.
// A destination with no orch strand recorded is not an error: the notice is logged and nothing is posted.
// A refusal or failure comes back as an error carrying the full line, and the notice is not retried.
func NotifyAskerHalt(location *lymcwd.Location, program string, tags creelengine.PostTags, line string) (posted bool, err error) {
	line = WithRunAutonomy(location, location.WorktreeName, line)
	return postNotice(location, "", program, line, tags, func() (string, bool, error) { return askerOrchStrand(location, OrchLive) })
}

// NotifyOrchAt sends line as creel mail to the orch strand of worktree itself.
// It is signed as program, and it reports whether the notice was posted.
// It takes no walk up the beam chain.
// A worktree whose orch state records no strand is not an error: the notice is logged and nothing is posted.
// A refusal or failure comes back as an error carrying the full line, and the notice is not retried.
func NotifyOrchAt(worktree *lymcwd.Location, program, line string) (posted bool, err error) {
	return postNotice(worktree, "", program, line, creelengine.PostTags{}, func() (string, bool, error) { return OrchStrandOf(worktree) })
}

// ParentStrand answers the orch strand a notice of pair goes to, by NotifyParent's routing.
// It also reports whether that orch's state records one.
func ParentStrand(pair *lymcwd.Location) (name string, recorded bool, err error) {
	return parentOrchStrand(pair, OrchLive)
}

// PostAsProgram sends line as creel mail carrying tags to the strand receiver, signed as program alone.
// It never claims the strand name the calling process carries, so the mail always comes from `<shortname>:<program>`.
// A post whose tags name a run goes to the autonomy module of the run's dobby while the module tends the run's posts.
// The receiver is recorded as its fallback.
// A refusal or failure comes back as an error carrying the full line, and the post is not retried.
func PostAsProgram(location *lymcwd.Location, receiver, program, line string, tags creelengine.PostTags) error {
	routed := orchroute.RunPostReceiver(location, tags.Run, orchroute.Receiver{Name: receiver, Recorded: true}, time.Now())
	receiver = routed.Name
	if routed.Fallback != "" {
		tags.Fallback = routed.Fallback
	}
	return postAsProgram(receiver, line, tags, func() (notifyPoster, error) {
		return creelcli.NewScopedProgramClient(location, "", program)
	})
}

// postAsProgram posts line carrying tags to receiver once through the client program builds.
func postAsProgram(receiver, line string, tags creelengine.PostTags, program func() (notifyPoster, error)) error {
	poster, err := program()
	if err != nil {
		return noticeError(line, err)
	}
	if _, err := poster.PostTagged(receiver, line, tags); err != nil {
		return noticeError(line, err)
	}
	return nil
}

// ParentOrchRecorded reports whether the orch a notice of pair goes to records an orch strand.
// The answer decides whether a run's driver is watched or silent.
func ParentOrchRecorded(pair *lymcwd.Location) (bool, error) {
	_, recorded, err := parentOrchStrand(pair, OrchLive)
	return recorded, err
}

// ParentOrchHeld reports whether the orch a notice of pair goes to records an orch strand, judged from files alone.
// It asks no reed server: an orch up the beam chain counts as live while reed's state holds its recorded strand.
// settled is false when the walk chose such an orch above its start, since a dead strand there would be passed over.
func ParentOrchHeld(pair *lymcwd.Location) (recorded, settled bool, err error) {
	settled = true
	_, recorded, err = parentOrchStrand(pair, func(worktree *lymcwd.Location) (bool, error) {
		held, err := orchroute.HoldsStrand(worktree)
		settled = settled && !held
		return held, err
	})
	return recorded, settled, err
}

// postNotice posts line carrying tags through creel to the orch strand orch answers.
// It signs the call as program scoped to slug from location, and an empty slug signs as the unscoped program.
// A notice whose tags name a run goes to the autonomy module of the run's dobby while the module tends the run's posts.
// The orch is the post's fallback.
func postNotice(location *lymcwd.Location, slug, program, line string, tags creelengine.PostTags, orch func() (string, bool, error)) (bool, error) {
	name, recorded, err := orch()
	if err != nil {
		return false, err
	}
	routed := orchroute.RunPostReceiver(location, tags.Run, orchroute.Receiver{Name: name, Recorded: recorded}, time.Now())
	if routed.Fallback != "" {
		tags.Fallback = routed.Fallback
	}
	resolved := func() (string, bool, error) { return routed.Name, routed.Recorded, nil }
	return notifyPrime(resolved, line, tags, os.Getenv(agentname.StrandNameEnv), notifyClientsOf(location, slug, program))
}

// notifyClientsOf returns the creel clients of location's worktree a notice posts through.
// The program client signs as program scoped to slug, and an empty slug signs as the unscoped program.
func notifyClientsOf(location *lymcwd.Location, slug, program string) notifyClients {
	return notifyClients{
		strand: func(strandClaim string) (notifyPoster, error) {
			return creelcli.NewStrandClient(location, strandClaim)
		},
		program: func() (notifyPoster, error) {
			return creelcli.NewScopedProgramClient(location, slug, program)
		},
	}
}

// NearestLiveParent answers the orch a notice of pair goes to, as the orch's agent name and worktree.
// It is the orch of the pair's parent while reed holds its strand, live or not.
// Otherwise it is the nearest live orch above, else the prime's.
// The answer's Worktree is empty for the prime.
func NearestLiveParent(pair *lymcwd.Location) (hubgeom.Parent, error) {
	return nearestLiveParent(pair, OrchLive)
}

// NoticeDestination answers the orch a notice starting at the worktree from goes to, as its agent name and worktree.
// It is the orch of from while reed holds its strand, live or not.
// Otherwise it is the nearest live orch above, else the prime's.
// The answer's Worktree is empty for the prime.
func NoticeDestination(from *lymcwd.Location) (hubgeom.Parent, error) {
	return orchroute.Destination(from, OrchLive)
}

// nearestLiveParent answers the orch a notice of pair goes to, deciding each candidate orch's liveness with live.
func nearestLiveParent(pair *lymcwd.Location, live func(worktree *lymcwd.Location) (bool, error)) (hubgeom.Parent, error) {
	parent, err := hubgeom.ResolveParent(pair)
	if err != nil {
		return hubgeom.Parent{}, err
	}
	start, err := worktreeOrPrime(pair, parent.Worktree)
	if err != nil {
		return hubgeom.Parent{}, err
	}
	return orchroute.Destination(start, live)
}

// askerOrchStrand answers the orch strand the agents of location reach as their parent.
// It also reports whether that orch's state records one.
func askerOrchStrand(location *lymcwd.Location, live func(worktree *lymcwd.Location) (bool, error)) (name string, recorded bool, err error) {
	return orchroute.Asker(location, live)
}

// parentOrchStrand answers the orch strand a notice of pair goes to, deciding liveness with live.
func parentOrchStrand(pair *lymcwd.Location, live func(worktree *lymcwd.Location) (bool, error)) (name string, recorded bool, err error) {
	return orchroute.FromPair(pair, live)
}

// nearestOrchStrand answers the orch strand a notice starting at start goes to, deciding liveness with live.
func nearestOrchStrand(start *lymcwd.Location, live func(worktree *lymcwd.Location) (bool, error)) (name string, recorded bool, err error) {
	return orchroute.From(start, live)
}

// worktreeOrPrime resolves the hub worktree named worktree.
// It falls back to the prime of the hub of location when worktree is empty or no longer exists.
func worktreeOrPrime(location *lymcwd.Location, worktree string) (*lymcwd.Location, error) {
	return orchroute.WorktreeOrPrime(location, worktree)
}

// PrimeOrchStrand answers the name of the orch strand of the prime of the hub that location's worktree belongs to.
// It reports whether the prime's orch state records one.
// A GUID the prime's reed state no longer holds is answered under the fixed `<shortname>:orch` name.
// Creel decides whether that strand is listed.
func PrimeOrchStrand(location *lymcwd.Location) (name string, recorded bool, err error) {
	prime, err := resolvePrime(location)
	if err != nil {
		return "", false, err
	}
	return OrchStrandOf(prime)
}

// OrchStrandOf answers the name of the orch strand of worktree and whether its orch state records one.
// The name is the one reed's state holds for the recorded GUID.
// A GUID reed no longer holds is answered under a fixed name:
// `<shortname>:orch` for the prime and `<shortname>:<slug>:orch` for a beam.
// Creel decides whether that strand is listed.
func OrchStrandOf(worktree *lymcwd.Location) (name string, recorded bool, err error) {
	return orchroute.StrandOf(worktree)
}

// resolvePrime resolves the prime worktree of the hub that location's worktree belongs to.
func resolvePrime(location *lymcwd.Location) (*lymcwd.Location, error) {
	return orchroute.Prime(location)
}

// notifyPrime posts line carrying tags to the orch strand orch answers.
// A strand claim naming a strand that is not an orch is tried first.
// A claim creel refuses as coming from outside that strand's pane falls back to posting once as the program.
func notifyPrime(orch func() (string, bool, error), line string, tags creelengine.PostTags, strandClaim string, clients notifyClients) (bool, error) {
	receiver, recorded, err := orch()
	if err != nil {
		return false, err
	}
	if !recorded {
		logger.Info("orch: notice not posted, no orch strand recorded", "line", line)
		return false, nil
	}
	if err := postSigned(receiver, line, tags, strandClaim, clients); err != nil {
		return false, err
	}
	return true, nil
}

// postSigned posts line carrying tags to receiver.
// A strand claim naming a strand that is not an orch is tried first.
// A claim creel refuses as coming from outside that strand's pane falls back to posting once as the program.
func postSigned(receiver, line string, tags creelengine.PostTags, strandClaim string, clients notifyClients) error {
	if claimsNonOrchStrand(strandClaim) {
		poster, err := clients.strand(strandClaim)
		if err != nil {
			return noticeError(line, err)
		}
		_, err = poster.PostTagged(receiver, line, tags)
		switch {
		case err == nil:
			return nil
		case !errors.Is(err, creelengine.ErrStrandClaimOutsidePane):
			return noticeError(line, err)
		}
	}
	return postAsProgram(receiver, line, tags, clients.program)
}

// claimsNonOrchStrand reports whether strandClaim names a strand whose role is not an orch's.
func claimsNonOrchStrand(strandClaim string) bool {
	name, err := agentname.Parse(strandClaim)
	return err == nil && !agentname.MatchesRole(name.Role, agentname.RoleOrch)
}

// noticeError wraps a failed post with the notice's full line.
// The caller's warning then holds the line, so the operator can recover it.
func noticeError(line string, err error) error {
	return fmt.Errorf("orch: the notice was not delivered: %w; notice: %s", err, line)
}
