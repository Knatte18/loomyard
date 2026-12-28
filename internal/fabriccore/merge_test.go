// merge_test.go tests the merge's source pick, sync classes, conclude checks and path mapping.

package fabriccore_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMergeSourceAndSync(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	yes, no := true, false

	t.Run("Source", func(t *testing.T) {
		t.Parallel()
		both := func(ancestry *bool, failed bool) fabriccore.MergeSourceFacts {
			return fabriccore.MergeSourceFacts{
				LocalSHA: "local", LocalFound: true, RemoteSHA: "remote", RemoteFound: true,
				LocalInRemote: ancestry, AncestryFailed: failed,
			}
		}
		tests := []struct {
			name      string
			facts     fabriccore.MergeSourceFacts
			wantSHA   string
			wantFound bool
			wantAsk   fabriccore.MergeAsk
		}{
			{"NeitherRef", fabriccore.MergeSourceFacts{}, "", false, ""},
			{"OnlyRemote", fabriccore.MergeSourceFacts{RemoteSHA: "remote", RemoteFound: true}, "remote", true, ""},
			{"OnlyLocal", fabriccore.MergeSourceFacts{LocalSHA: "local", LocalFound: true}, "local", true, ""},
			{"Equal", fabriccore.MergeSourceFacts{LocalSHA: "same", LocalFound: true, RemoteSHA: "same", RemoteFound: true}, "same", true, ""},
			{"LocalBehindRemote", both(&yes, false), "remote", true, ""},
			{"LocalNotBehindRemote", both(&no, false), "local", true, ""},
			{"FailedAncestry", both(nil, true), "local", true, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				sha, found, ask := fabriccore.PickMergeSource(tt.facts)
				if sha != tt.wantSHA || found != tt.wantFound || ask != tt.wantAsk {
					t.Errorf("PickMergeSource() = %q, %v, %q; want %q, %v, %q", sha, found, ask, tt.wantSHA, tt.wantFound, tt.wantAsk)
				}
			})
		}
	})

	t.Run("Sync", func(t *testing.T) {
		t.Parallel()
		read := func(fetched bool, upstreamInHead, headInUpstream *bool) fabriccore.SyncFacts {
			return fabriccore.SyncFacts{
				Fetched: fetched, HasUpstream: true, Upstream: "up", Head: "head",
				UpstreamInHead: upstreamInHead, HeadInUpstream: headInUpstream,
			}
		}
		tests := []struct {
			name      string
			facts     fabriccore.SyncFacts
			wantClass fabriccore.SyncClass
			wantAsk   fabriccore.MergeAsk
		}{
			{"NoUpstream", fabriccore.SyncFacts{}, fabriccore.SyncNoUpstream, ""},
			{"Equal", fabriccore.SyncFacts{HasUpstream: true, Upstream: "up", Head: "up"}, fabriccore.SyncEqual, ""},
			{"GuardAhead", read(false, &yes, nil), fabriccore.SyncAhead, ""},
			{"GuardBehind", read(false, &no, &yes), fabriccore.SyncBehind, ""},
			{"GuardDiverged", read(false, &no, &no), fabriccore.SyncDiverged, ""},
			{"StepBehind", read(true, nil, &yes), fabriccore.SyncBehind, ""},
			{"StepAhead", read(true, &yes, &no), fabriccore.SyncAhead, ""},
			{"StepDiverged", read(true, &no, &no), fabriccore.SyncDiverged, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				class, ask := fabriccore.JudgeSync(tt.facts)
				if class != tt.wantClass || ask != tt.wantAsk {
					t.Errorf("JudgeSync() = %q, %q; want %q, %q", class, ask, tt.wantClass, tt.wantAsk)
				}
			})
		}
	})
}

func TestConcludeRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	yes, no := true, false
	// side is a staged side with start "start" and source "source", changed by each of edits.
	side := func(edits ...func(*fabriccore.ConcludeSideFacts)) fabriccore.ConcludeSideFacts {
		facts := fabriccore.ConcludeSideFacts{Outcome: fabriccore.MergeOutcomeStaged, Start: "start", Source: "source"}
		for _, edit := range edits {
			edit(&facts)
		}
		return facts
	}
	committed := func(f *fabriccore.ConcludeSideFacts) { f.Committed = "done" }
	squash := func(f *fabriccore.ConcludeSideFacts) { f.Squash = true }
	outcome := func(o string) func(*fabriccore.ConcludeSideFacts) {
		return func(f *fabriccore.ConcludeSideFacts) { f.Outcome = o }
	}
	head := func(sha string) func(*fabriccore.ConcludeSideFacts) {
		return func(f *fabriccore.ConcludeSideFacts) { f.Head = sha }
	}
	mergeHeads := func(heads ...string) func(*fabriccore.ConcludeSideFacts) {
		return func(f *fabriccore.ConcludeSideFacts) { f.MergeHeadsRead, f.MergeHeads = true, heads }
	}
	mergeHeadPresent := func(v *bool) func(*fabriccore.ConcludeSideFacts) {
		return func(f *fabriccore.ConcludeSideFacts) { f.MergeHeadPresent = v }
	}
	sourceInHead := func(v *bool) func(*fabriccore.ConcludeSideFacts) {
		return func(f *fabriccore.ConcludeSideFacts) { f.SourceInHead = v }
	}
	dirty := func(v *bool) func(*fabriccore.ConcludeSideFacts) {
		return func(f *fabriccore.ConcludeSideFacts) { f.TrackedDirty = v }
	}
	parents := func(shas ...string) func(*fabriccore.ConcludeSideFacts) {
		return func(f *fabriccore.ConcludeSideFacts) { f.HeadParentsRead, f.HeadParents = true, shas }
	}

	t.Run("Abort", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name      string
			facts     fabriccore.ConcludeSideFacts
			wantClass fabriccore.MergeAbortClass
			wantAsk   fabriccore.MergeAsk
		}{
			// The recorded commit alone refuses, even with the head put back on the start.
			{"RecordedCommitWithHeadOnStart", side(committed, head("start")), fabriccore.MergeAbortLanded, ""},
			{"FastForwardedReadsTheHead", side(outcome(fabriccore.MergeOutcomeFastForwarded)), "", fabriccore.MergeAskHead},
			{"HeadOnStart", side(head("start")), fabriccore.MergeAbortReset, ""},
			{"StagedHeadMovedReadsTheMergeHead", side(head("moved")), "", fabriccore.MergeAskMergeHeadExists},
			{"ConflictedHeadMoved", side(outcome(fabriccore.MergeOutcomeConflicted), head("moved"), mergeHeadPresent(&no), parents("start")), fabriccore.MergeAbortMoved, ""},
			{"StagedHeadOnSource", side(head("source"), mergeHeadPresent(&no), parents("base")), fabriccore.MergeAbortMoved, ""},
			{"StagedHeadOnItsConclude", side(head("landed"), mergeHeadPresent(&no), parents("start", "source")), fabriccore.MergeAbortLanded, ""},
			{"SquashHeadMoved", side(squash, head("moved")), fabriccore.MergeAbortLanded, ""},
			{"FastForwardedHeadOnSource", side(outcome(fabriccore.MergeOutcomeFastForwarded), head("source")), fabriccore.MergeAbortReset, ""},
			{"FastForwardedHeadMoved", side(outcome(fabriccore.MergeOutcomeFastForwarded), head("moved")), fabriccore.MergeAbortMoved, ""},
			{"NoOutcomeHeadOnSource", side(outcome(""), head("source")), fabriccore.MergeAbortReset, ""},
			{"NoOutcomeHeadMoved", side(outcome(""), head("moved")), fabriccore.MergeAbortMoved, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				class, ask := fabriccore.JudgeMergeAbort(tt.facts)
				if class != tt.wantClass || ask != tt.wantAsk {
					t.Errorf("JudgeMergeAbort() = %q, %q; want %q, %q", class, ask, tt.wantClass, tt.wantAsk)
				}
			})
		}
	})

	t.Run("RecordedMergeGone", func(t *testing.T) {
		t.Parallel()
		moved := []func(*fabriccore.ConcludeSideFacts){mergeHeads(), head("start"), sourceInHead(&no)}
		tests := []struct {
			name     string
			facts    fabriccore.ConcludeSideFacts
			wantGone bool
			wantAsk  fabriccore.MergeAsk
		}{
			{"RecordedCommit", side(committed), false, ""},
			{"FastForwarded", side(outcome(fabriccore.MergeOutcomeFastForwarded)), false, ""},
			{"Squash", side(squash), false, ""},
			{"TheRecordedMergeIsLive", side(mergeHeads("source")), false, ""},
			{"SourceAlreadyLanded", side(mergeHeads("other"), head("moved"), sourceInHead(&yes)), false, ""},
			{"ALiveUnrelatedMerge", side(mergeHeads("other"), head("start"), sourceInHead(&no)), true, ""},
			{"ALiveOctopusCarryingTheSource", side(mergeHeads("source", "decoy"), head("start"), sourceInHead(&no)), true, ""},
			{"NoMergeAndClean", side(append(moved, dirty(&no))...), false, ""},
			{"StagedContentWithNoMerge", side(append(moved, dirty(&yes))...), true, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				gone, ask := fabriccore.JudgeRecordedMergeGone(tt.facts)
				if gone != tt.wantGone || ask != tt.wantAsk {
					t.Errorf("JudgeRecordedMergeGone() = %v, %q; want %v, %q", gone, ask, tt.wantGone, tt.wantAsk)
				}
			})
		}
	})

	t.Run("Adoption", func(t *testing.T) {
		t.Parallel()
		landed := func(edits ...func(*fabriccore.ConcludeSideFacts)) fabriccore.ConcludeSideFacts {
			return side(append([]func(*fabriccore.ConcludeSideFacts){head("landed"), mergeHeadPresent(&no)}, edits...)...)
		}
		tests := []struct {
			name      string
			facts     fabriccore.ConcludeSideFacts
			wantSHA   string
			wantAdopt bool
			wantAsk   fabriccore.MergeAsk
		}{
			{"HeadOnStart", side(head("start")), "", false, ""},
			{"AMergeStillLive", side(head("landed"), mergeHeadPresent(&yes)), "", false, ""},
			{"ASquashConcludeLandedByHand", landed(squash), "", false, ""},
			{"StartThenSource", landed(parents("start", "source")), "landed", true, ""},
			{"AnOctopusCarryingTheSource", landed(parents("start", "source", "decoy")), "", false, ""},
			{"SourceInTheWrongPosition", landed(parents("source", "start")), "", false, ""},
			{"AnOrdinaryCommit", landed(parents("start")), "", false, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				sha, adopt, ask := fabriccore.JudgeConcludeAdoption(tt.facts)
				if sha != tt.wantSHA || adopt != tt.wantAdopt || ask != tt.wantAsk {
					t.Errorf("JudgeConcludeAdoption() = %q, %v, %q; want %q, %v, %q", sha, adopt, ask, tt.wantSHA, tt.wantAdopt, tt.wantAsk)
				}
			})
		}
	})
}

func TestUnifyConflictPaths(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name           string
		code, records  []string
		anchorRel      string
		want           []string
		wantUnmappable bool
	}{
		{"BothSidesAreListed", []string{"z-code.txt"}, []string{"apps/backend/_lym/foo.md"}, "apps/backend", []string{"apps/backend/_lym/foo.md", "z-code.txt"}, false},
		{"ARecordsPathOutsideTheWiredNamesIsUnmappable", nil, []string{"README.md"}, ".", []string{}, true},
		{"APathBothSidesListIsUnmappable", []string{"_lym/config.yaml"}, []string{"_lym/config.yaml"}, ".", []string{"_lym/config.yaml"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, unmappable := fabriccore.UnifyConflictPaths(tt.code, tt.records, tt.anchorRel, []string{"_lym"}, '/')
			if got == nil || !slices.Equal(got, tt.want) || unmappable != tt.wantUnmappable {
				t.Errorf("UnifyConflictPaths() = %#v, %v; want %#v, %v", got, unmappable, tt.want, tt.wantUnmappable)
			}
		})
	}
}
