// manifestcandidate.go builds the items a launch may deliver, each with the proof an artifact of the launch must hold.
// Only an engine knows which of its artifacts carries an item.

package shuttleengine

// ManifestCandidate is one item a launch may deliver.
// In names the artifact its delivery is read back from, in the engine's own set Artifact;
// the zero value names none, so the manifest keeps the item as listed.
// Proof is the exact text or hook command the artifact holds when the delivery reached the launch.
type ManifestCandidate[Artifact any] struct {
	Item  ManifestItem
	In    Artifact
	Proof string
}

// PromptEngineCandidate returns the item naming how the spec's prompt was fitted to its engine.
func PromptEngineCandidate[Artifact any](spec Spec) ManifestCandidate[Artifact] {
	key := PromptEngineKey
	if spec.HandWrittenPrompt {
		key = HandWrittenPromptKey
	}
	return ManifestCandidate[Artifact]{Item: ManifestItem{Channel: ChannelPromptEngine, Key: key, Delivery: DeliveryDelivered}}
}

// PassageCandidates returns one item per standing passage, each carried by the artifact in.
func PassageCandidates[Artifact any](passages []Passage, in Artifact) []ManifestCandidate[Artifact] {
	var candidates []ManifestCandidate[Artifact]
	for _, passage := range passages {
		candidates = append(candidates, ManifestCandidate[Artifact]{
			Item:  ManifestItem{Channel: ChannelStandingPassage, Key: passage.Slug, Engine: passage.Engine, Delivery: DeliveryDelivered},
			In:    in,
			Proof: passage.Text,
		})
	}
	return candidates
}

// FileEntryCandidates returns one item per heddle file entry, each carried by the instruction file in.
func FileEntryCandidates[Artifact any](entries []Passage, in Artifact) []ManifestCandidate[Artifact] {
	var candidates []ManifestCandidate[Artifact]
	for _, entry := range entries {
		candidates = append(candidates, ManifestCandidate[Artifact]{
			Item:  ManifestItem{Channel: ChannelInstructionSource, Key: HeddleFileKeyPrefix + entry.Slug, Engine: entry.Engine, Delivery: DeliveryDelivered},
			In:    in,
			Proof: entry.Text,
		})
	}
	return candidates
}

// NoticeTexts are the fixed texts one launch composed for its session; an empty text is one the session does not get.
type NoticeTexts struct {
	// Deny is the notice announcing the launch's denies.
	Deny string
	// SubagentPassage is the passage on the session's subagents.
	SubagentPassage string
}

// NoticeCandidates returns one item per fixed text a session gets, each carried by the artifact in.
// The creel trust sentence, which every session gets, is among them.
func NoticeCandidates[Artifact any](texts NoticeTexts, in Artifact) []ManifestCandidate[Artifact] {
	notices := []struct{ key, text string }{
		{DenyNoticeKey, texts.Deny},
		{CreelTrustKey, CreelTrustSentence},
		{SubagentPassageKey, texts.SubagentPassage},
	}
	var candidates []ManifestCandidate[Artifact]
	for _, notice := range notices {
		if notice.text == "" {
			continue
		}
		candidates = append(candidates, ManifestCandidate[Artifact]{
			Item:  ManifestItem{Channel: ChannelNotice, Key: notice.key, Delivery: DeliveryDelivered},
			In:    in,
			Proof: notice.text,
		})
	}
	return candidates
}
