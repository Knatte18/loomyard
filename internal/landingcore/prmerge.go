// prmerge.go holds the choices about the merge of a pull request on GitHub.
// They cover squashing, the retry of a refused merge, the refusal's reason and the wait behind the parent's push.

package landingcore

import "fmt"

// MergeRetryAsk names the choice about a GitHub merge that MergeRetry answers.
type MergeRetryAsk int

// The choices about a merge.
const (
	// MergeAskSquash asks whether the merge squashes.
	MergeAskSquash MergeRetryAsk = iota
	// MergeAskRefused asks what follows a refused merge.
	MergeAskRefused
	// MergeAskReason asks for the reason of a refusal that stands.
	MergeAskReason
	// MergeAskParentPush asks whether the parent's push holds the merge back.
	MergeAskParentPush
)

// MergeRefusalKind classifies a refused merge.
type MergeRefusalKind int

// The kinds of a refused merge.
const (
	// MergeRefusedOther is every refusal but the two below.
	MergeRefusedOther MergeRefusalKind = iota
	// MergeRefusedMethod is a merge method the repository does not allow.
	MergeRefusedMethod
	// MergeRefusedPending is a refusal a retry may clear.
	MergeRefusedPending
)

// MergeStep is what follows a refused merge.
type MergeStep int

// The steps after a refusal.
const (
	// MergeHalt halts with the refusal's reason.
	MergeHalt MergeStep = iota
	// MergeReadState reads GitHub's merge state.
	MergeReadState
	// MergeCheckDeadline reads whether the retry window has passed.
	MergeCheckDeadline
	// MergeAgain sleeps and merges again.
	MergeAgain
)

// MergeRetryFacts is what one choice about a merge is made from; each Ask reads the fields of its own group.
type MergeRetryFacts struct {
	// Ask is the choice asked for.
	Ask MergeRetryAsk

	// SquashSet is the landing's squash setting, and AtOnce a parent that takes its pull request with no review.
	SquashSet, AtOnce bool

	// Kind is the refusal's kind, and Message GitHub's message.
	Kind    MergeRefusalKind
	Message string
	// StateRead marks a read merge state.
	// MergeableNow marks a state that can merge, and Uncomputed one whose mergeability is not computed.
	// Causes names why it cannot merge.
	StateRead, MergeableNow, Uncomputed bool
	Causes                              string
	// DeadlineRead marks a read of the retry window, and BeforeDeadline one that has not passed.
	DeadlineRead, BeforeDeadline bool
	// URL is the pull request's web address, Slug the run's slug, and Beam marks a beam's landing.
	URL, Slug string
	Beam      bool
	// ModeKey and SquashKey are the names of beam.pull_request and of the squash setting.
	ModeKey, SquashKey string

	// Refused and Owed are the state of the parent branch's push, and WayForward the way out of a refused one.
	Refused, Owed      bool
	WayForward, Branch string
	// Producer is the calling row's name, Prefix opens a halt, and RefusedKind names its halt kind.
	Producer, Prefix, RefusedKind string
}

// MergeRetryAnswer answers one choice about a merge; each Ask sets the fields of its own group.
type MergeRetryAnswer struct {
	// Squash marks a merge that squashes.
	Squash bool
	// Step is what follows a refusal.
	Step MergeStep
	// Reason is the reason of a refusal that stands.
	Reason string
	// Stop ends the call when the parent's push holds the merge back.
	Stop Stop
}

// MergeRetry answers one choice about the merge of a pull request on GitHub.
// A merge squashes when the setting says so, and always with no review.
// A pending refusal, or another one GitHub's merge state says can merge, is retried inside the window.
// A parent whose push is refused halts, and one that owes a push is waited out.
func MergeRetry(f MergeRetryFacts) MergeRetryAnswer {
	switch f.Ask {
	case MergeAskSquash:
		return MergeRetryAnswer{Squash: f.SquashSet || f.AtOnce}
	case MergeAskRefused:
		if f.Kind == MergeRefusedOther && !f.StateRead {
			return MergeRetryAnswer{Step: MergeReadState}
		}
		retry := f.Kind == MergeRefusedPending || f.Kind == MergeRefusedOther && f.MergeableNow
		switch {
		case retry && !f.DeadlineRead:
			return MergeRetryAnswer{Step: MergeCheckDeadline}
		case retry && f.BeforeDeadline:
			return MergeRetryAnswer{Step: MergeAgain}
		}
		return MergeRetryAnswer{Step: MergeHalt}
	case MergeAskReason:
		return MergeRetryAnswer{Reason: mergeRefusalReason(f)}
	}
	switch {
	case f.Refused:
		return MergeRetryAnswer{Stop: Stop{Kind: StopHalt, HaltKind: f.RefusedKind, Reason: fmt.Sprintf("%sthe push of parent branch %q is refused, so GitHub would merge into a base that lacks its landings; way forward: %s; then, once that cleared the refusal, run `lym loom resume` in the task worktree", f.Prefix, f.Branch, f.WayForward)}}
	case f.Owed:
		return MergeRetryAnswer{Stop: Stop{Kind: StopTransient, Reason: fmt.Sprintf("landingshed: %s: parent branch %q still owes the push of a landing, so GitHub would merge into a stale base; the landing's re-step goes on once origin holds it", f.Producer, f.Branch)}}
	}
	return MergeRetryAnswer{}
}

// mergeRefusalReason words a merge GitHub refused for good, or kept refusing past the retry window.
// A method refusal names the squash setting, or the repository's settings for a parent that always squashes.
// A beam's refusal never names a cancel.
// A state that can merge names the resume alone.
// A state whose only cause is an uncomputed mergeability names waiting for it.
func mergeRefusalReason(f MergeRetryFacts) string {
	reported := ""
	if f.StateRead {
		if f.MergeableNow {
			return fmt.Sprintf("GitHub refused to merge pull request %s: %s, yet GitHub now reports it can merge; way forward: run lym loom resume, which retries the merge", f.URL, f.Message)
		}
		reported = "; GitHub reports: " + f.Causes
		if f.Uncomputed {
			wait := "wait until GitHub computes whether the pull request can merge"
			if f.Beam {
				wait += fmt.Sprintf(", which lym beam pr status %s shows", f.Slug)
			}
			return fmt.Sprintf("GitHub refused to merge pull request %s: %s%s; way forward: %s, then run lym loom resume", f.URL, f.Message, reported, wait)
		}
	}
	if f.Beam {
		check := fmt.Sprintf("check the pull request with lym beam pr status %s, then run lym loom resume", f.Slug)
		if f.Kind == MergeRefusedMethod {
			return fmt.Sprintf("GitHub refused the squash merge of pull request %s: %s; way forward: allow squash merging in the repository's settings on GitHub, since a beam always lands by squash, then %s", f.URL, f.Message, check)
		}
		return fmt.Sprintf("GitHub refused to merge pull request %s: %s%s; way forward: settle on GitHub what the message names, then %s", f.URL, f.Message, reported, check)
	}
	if f.Kind == MergeRefusedMethod && f.AtOnce {
		return fmt.Sprintf("GitHub refused the squash merge of pull request %s: %s; way forward: allow squash merging in the repository's settings on GitHub, since a landing whose %s is trail always squashes, then run lym loom resume", f.URL, f.Message, f.ModeKey)
	}
	if f.Kind == MergeRefusedMethod {
		return fmt.Sprintf("GitHub refused the merge method for pull request %s: %s; way forward: set %s to the method the repository allows with lym config landing --set squash=<true|false> in the prime worktree, or allow the method in the repository's settings, then run lym loom resume", f.URL, f.Message, f.SquashKey)
	}
	return fmt.Sprintf("GitHub refused to merge pull request %s: %s%s; way forward: a second person approves the pull request again or settles the required check or conflict on GitHub, then runs lym loom resume; or the operator runs lym batten cancel %s", f.URL, f.Message, reported, f.Slug)
}
