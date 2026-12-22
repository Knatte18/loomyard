// clireset.go decides how the reset verb moves the branch.
// It also decides whether the run's records are pushed and what the verb answers after its fabric sync.

package webstercore

// ResetModeFacts is what decides how a reset reaches the worktree.
type ResetModeFacts struct {
	// FabricOpener reports whether a fabric opener is wired.
	FabricOpener bool
}

// ResetMode is how a reset reads its branch and parent and moves the branch.
type ResetMode int

const (
	// ResetModeFabric moves the branch in process through fabric.
	ResetModeFabric ResetMode = iota
	// ResetModeStandalone keeps uncommitted changes and touches no remote.
	ResetModeStandalone
)

// ChooseResetMode returns the mode a reset runs in.
func ChooseResetMode(f ResetModeFacts) ResetMode {
	if f.FabricOpener {
		return ResetModeFabric
	}
	return ResetModeStandalone
}

// PushesRecords reports whether a reset pushes the run's records:
// a pusher is wired and neither git nor pushing is skipped.
func PushesRecords(hasPusher, skipGit, skipPush bool) bool {
	return hasPusher && !skipGit && !skipPush
}

// ResetPushOutcome is how the records push after a reset's fabric sync ended.
type ResetPushOutcome int

const (
	// ResetPushNotRun is no push attempted.
	ResetPushNotRun ResetPushOutcome = iota
	// ResetPushed is a push that returned no failure.
	ResetPushed
	// ResetPushHandedOver is a push refused because another machine holds the run.
	ResetPushHandedOver
	// ResetPushFailed is a push that failed for any other reason.
	ResetPushFailed
)

// ResetSyncFacts is how a reset's fabric sync and records push went.
type ResetSyncFacts struct {
	SyncFailed bool
	// Committed reports whether the sync's records commit landed.
	Committed bool
	Push      ResetPushOutcome
}

// ResetSyncAnswer is what the reset verb answers after its fabric sync.
type ResetSyncAnswer int

const (
	// ResetSyncRefuseUnpushed refuses with the sync's way forward and pushes nothing.
	ResetSyncRefuseUnpushed ResetSyncAnswer = iota
	// ResetSyncRefusePushed refuses with the sync's way forward, the landed commit pushed.
	ResetSyncRefusePushed
	// ResetSyncRefuseHandedOver refuses over the failed sync with the hand-over's text and the push's error.
	ResetSyncRefuseHandedOver
	// ResetSyncRefusePushFailed refuses with the sync's way forward and the push's error.
	ResetSyncRefusePushFailed
	// ResetSyncOK succeeds.
	ResetSyncOK
	// ResetSyncOKPushFailed succeeds and reports the push's error.
	ResetSyncOKPushFailed
	// ResetSyncHandedOver refuses a synced reset because the run was handed over.
	ResetSyncHandedOver
)

// AnswerResetSync returns the reset verb's answer for the sync and push f describes.
func AnswerResetSync(f ResetSyncFacts) ResetSyncAnswer {
	if f.SyncFailed {
		switch {
		case !f.Committed:
			return ResetSyncRefuseUnpushed
		case f.Push == ResetPushHandedOver:
			return ResetSyncRefuseHandedOver
		case f.Push == ResetPushFailed:
			return ResetSyncRefusePushFailed
		default:
			return ResetSyncRefusePushed
		}
	}
	switch f.Push {
	case ResetPushHandedOver:
		return ResetSyncHandedOver
	case ResetPushFailed:
		return ResetSyncOKPushFailed
	default:
		return ResetSyncOK
	}
}
