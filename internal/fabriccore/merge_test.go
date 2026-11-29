// merge_test.go tests the merge's guard reasons, record, source pick, sync classes, conclude checks and path mapping.

package fabriccore_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMergeReasons(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Aggregation", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			reasons []string
			want    []string
		}{
			{
				"Unsorted",
				[]string{fabriccore.MergeReasonWorktreeDirty, fabriccore.MergeReasonAlreadyInProgress},
				[]string{"merge already in progress", "worktree dirty"},
			},
			{
				"Duplicates",
				[]string{fabriccore.MergeReasonNotSynced, fabriccore.MergeReasonNotSynced, fabriccore.MergeReasonSourceNotFound},
				[]string{"branch not synced to upstream", "source branch not found"},
			},
			{"Empty", nil, []string{}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got := fabriccore.MergeGuardReasons(tt.reasons)
				if got == nil || !slices.Equal(got, tt.want) {
					t.Errorf("MergeGuardReasons(%v) = %#v; want %#v", tt.reasons, got, tt.want)
				}
			})
		}
	})

	t.Run("ClosedSet", func(t *testing.T) {
		t.Parallel()
		pinned := map[string]string{
			"MergeReasonAlreadyInProgress":   "merge already in progress",
			"MergeReasonUnresolvedConflicts": "unresolved conflicts remain",
			"MergeReasonWorktreeDirty":       "worktree dirty",
			"MergeReasonNotSynced":           "branch not synced to upstream",
			"MergeReasonSourceNotFound":      "source branch not found",
			"MergeReasonNotFabricManaged":    "source branch is not fabric-managed",
			"MergeReasonDetachedHead":        "checkout is not on a branch",
			"MergeReasonAttemptIncomplete":   "merge attempt did not reach both sides",
			"MergeReasonConcludeLanded":      "merge conclude already landed",
			"MergeReasonRecordedMergeGone":   "checkout no longer carries the recorded merge",
		}

		declared := map[string]bool{}
		scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal/fabriccore"}, Shallow: true}, func(f *scankit.File) {
			file := path.Base(f.Rel)
			for _, decl := range f.AST(t, parser.SkipObjectResolution).Decls {
				genDecl, ok := decl.(*ast.GenDecl)
				if !ok || genDecl.Tok != token.CONST {
					continue
				}
				for _, spec := range genDecl.Specs {
					valueSpec := spec.(*ast.ValueSpec)
					for i, name := range valueSpec.Names {
						if !strings.HasPrefix(name.Name, "MergeReason") {
							continue
						}
						declared[name.Name] = true
						if file != "mergereasons.go" {
							t.Errorf("const %s is declared in %s; want mergereasons.go", name.Name, file)
						}
						value := ""
						if i < len(valueSpec.Values) {
							if lit, ok := valueSpec.Values[i].(*ast.BasicLit); ok {
								value, _ = strconv.Unquote(lit.Value)
							}
						}
						if want, ok := pinned[name.Name]; !ok || value != want {
							t.Errorf("const %s = %q; want the pinned literal %q (pinned %v)", name.Name, value, want, ok)
						}
					}
				}
			}
		})
		scankit.RequireFloor(t, scanned, 10, "merge-reason closed-set scan")
		for name := range pinned {
			if !declared[name] {
				t.Errorf("pinned const %s is declared in no production file", name)
			}
		}
	})
}

func TestMergeRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		staged   = fabriccore.MergeOutcomeStaged
		upToDate = fabriccore.MergeOutcomeAlreadyUpToDate
	)
	outcomes := func(warp, weft string) fabriccore.MergeRecord {
		return fabriccore.MergeRecord{WarpOutcome: warp, WeftOutcome: weft}
	}
	committed := func(warp, weft string) fabriccore.MergeRecord {
		return fabriccore.MergeRecord{WarpCommitted: warp, WeftCommitted: weft}
	}

	tests := []struct {
		name                                 string
		record                               fabriccore.MergeRecord
		wantLanded, wantUpToDate, wantUnmade bool
	}{
		{"NeitherSideLanded", committed("", ""), false, false, true},
		{"WarpOnlyLanded", committed("abc123", ""), true, false, true},
		{"WeftOnlyLanded", committed("", "def456"), true, false, true},
		{"BothSidesLanded", committed("abc123", "def456"), true, false, true},
		{"BothUpToDate", outcomes(upToDate, upToDate), false, true, false},
		{"WarpUpToDateWeftStaged", outcomes(upToDate, staged), false, false, false},
		{"WarpStagedWeftUpToDate", outcomes(staged, upToDate), false, false, false},
		{"NeitherUpToDate", outcomes(staged, staged), false, false, false},
		{"OnlyWarpReached", outcomes(staged, ""), false, false, true},
		{"OnlyWeftReached", outcomes("", upToDate), false, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.record.LandedConcludeCommit(); got != tt.wantLanded {
				t.Errorf("LandedConcludeCommit() = %v; want %v", got, tt.wantLanded)
			}
			if got := tt.record.BothSidesAlreadyUpToDate(); got != tt.wantUpToDate {
				t.Errorf("BothSidesAlreadyUpToDate() = %v; want %v", got, tt.wantUpToDate)
			}
			if got := fabriccore.MergeAttemptIncomplete(tt.record); got != tt.wantUnmade {
				t.Errorf("MergeAttemptIncomplete() = %v; want %v", got, tt.wantUnmade)
			}
		})
	}
}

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
			{"DifferingAsksTheAncestry", both(nil, false), "", false, fabriccore.MergeAskLocalInRemote},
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
			{"AsksTheHead", fabriccore.SyncFacts{HasUpstream: true, Upstream: "up"}, "", fabriccore.MergeAskHead},
			{"Equal", fabriccore.SyncFacts{HasUpstream: true, Upstream: "up", Head: "up"}, fabriccore.SyncEqual, ""},
			{"GuardAsksUpstreamInHeadFirst", read(false, nil, nil), "", fabriccore.MergeAskUpstreamInHead},
			{"GuardAhead", read(false, &yes, nil), fabriccore.SyncAhead, ""},
			{"GuardAsksHeadInUpstreamNext", read(false, &no, nil), "", fabriccore.MergeAskHeadInUpstream},
			{"GuardBehind", read(false, &no, &yes), fabriccore.SyncBehind, ""},
			{"GuardDiverged", read(false, &no, &no), fabriccore.SyncDiverged, ""},
			{"StepAsksHeadInUpstreamFirst", read(true, nil, nil), "", fabriccore.MergeAskHeadInUpstream},
			{"StepBehind", read(true, nil, &yes), fabriccore.SyncBehind, ""},
			{"StepAsksUpstreamInHeadNext", read(true, nil, &no), "", fabriccore.MergeAskUpstreamInHead},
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

	t.Run("MayHaveLanded", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name       string
			facts      fabriccore.ConcludeSideFacts
			wantLanded bool
			wantAsk    fabriccore.MergeAsk
		}{
			// The recorded commit alone refuses, even with the head put back on the start.
			{"RecordedCommitWithHeadOnStart", side(committed, head("start")), true, ""},
			{"FastForwardedIsNotChecked", side(outcome(fabriccore.MergeOutcomeFastForwarded)), false, ""},
			{"UpToDateIsNotChecked", side(outcome(fabriccore.MergeOutcomeAlreadyUpToDate)), false, ""},
			{"NeverStartedIsNotChecked", side(outcome("")), false, ""},
			{"StagedAsksTheHead", side(), false, fabriccore.MergeAskHead},
			{"HeadOnStart", side(head("start")), false, ""},
			{"ConflictedHeadMoved", side(outcome(fabriccore.MergeOutcomeConflicted), head("moved")), true, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				landed, ask := fabriccore.ConcludeMayHaveLanded(tt.facts)
				if landed != tt.wantLanded || ask != tt.wantAsk {
					t.Errorf("ConcludeMayHaveLanded() = %v, %q; want %v, %q", landed, ask, tt.wantLanded, tt.wantAsk)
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
			{"AsksTheMergeHeads", side(), false, fabriccore.MergeAskMergeHeads},
			{"TheRecordedMergeIsLive", side(mergeHeads("source")), false, ""},
			{"AsksTheHead", side(mergeHeads()), false, fabriccore.MergeAskHead},
			{"AsksWhetherTheSourceLanded", side(mergeHeads(), head("start")), false, fabriccore.MergeAskSourceInHead},
			{"SourceAlreadyLanded", side(mergeHeads("other"), head("moved"), sourceInHead(&yes)), false, ""},
			{"ALiveUnrelatedMerge", side(mergeHeads("other"), head("start"), sourceInHead(&no)), true, ""},
			{"ALiveOctopusCarryingTheSource", side(mergeHeads("source", "decoy"), head("start"), sourceInHead(&no)), true, ""},
			{"NoMergeAsksTheDirtiness", side(moved...), false, fabriccore.MergeAskTrackedDirty},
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
			{"AsksTheHead", side(), "", false, fabriccore.MergeAskHead},
			{"HeadOnStart", side(head("start")), "", false, ""},
			{"AsksForALiveMerge", side(head("landed")), "", false, fabriccore.MergeAskMergeHeadExists},
			{"AMergeStillLive", side(head("landed"), mergeHeadPresent(&yes)), "", false, ""},
			{"ASquashConcludeLandedByHand", landed(squash), "", false, ""},
			{"AsksTheParents", landed(), "", false, fabriccore.MergeAskHeadParents},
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

	t.Run("Unify", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name           string
			code, records  []string
			anchorRel      string
			want           []string
			wantUnmappable bool
		}{
			{"CodePassThrough", []string{"warp-file.txt", "sub/warp-other.txt"}, nil, ".", []string{"sub/warp-other.txt", "warp-file.txt"}, false},
			{"IdentityAtMultiSegmentAnchor", nil, []string{"apps/backend/_lym/pattern/foo.md"}, "apps/backend", []string{"apps/backend/_lym/pattern/foo.md"}, false},
			{"BackslashInAnAnchorNameIsNotSplit", nil, []string{`weird\name/_lym/foo.md`}, `weird\name`, []string{`weird\name/_lym/foo.md`}, false},
			{"RecordsPathOutsideTheWiredSet", nil, []string{"README.md"}, ".", []string{}, true},
			{"RecordsRootFile", nil, []string{"warp-binding.yaml"}, ".", []string{}, true},
			{"BothSidesCollide", []string{"_lym/config.yaml"}, []string{"_lym/config.yaml"}, ".", []string{"_lym/config.yaml"}, true},
			{
				"MergedListSorted",
				[]string{"z-warp.txt", "a-warp.txt"}, []string{"_lym/z-weft.txt", "_lym/a-weft.txt"}, ".",
				[]string{"_lym/a-weft.txt", "_lym/z-weft.txt", "a-warp.txt", "z-warp.txt"}, false,
			},
			{"EmptyInputsGiveANonNilList", nil, nil, ".", []string{}, false},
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
	})

	// A '/' host never converts a separator, so these rows pass the separator that anchorRel is spelled with.
	t.Run("VisibleAcrossSeparators", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name      string
			path      string
			anchorRel string
			separator rune
			want      bool
		}{
			{"WindowsMultiSegmentAnchor", "apps/backend/_lym/pattern/foo.md", `apps\backend`, '\\', true},
			{"WindowsMultiSegmentAnchorOtherName", "apps/backend/.lym/scratch/foo.md", `apps\backend`, '\\', true},
			{"WindowsMultiSegmentAnchorOutsideTheWiredSet", "apps/backend/README.md", `apps\backend`, '\\', false},
			{"WindowsSingleSegmentAnchor", "backend/_lym/foo.md", "backend", '\\', true},
			{"PosixBackslashInNameIsNotSplit", `weird\name/_lym/foo.md`, `weird\name`, '/', true},
			{"PosixBackslashInNameSlashSpelling", "weird/name/_lym/foo.md", `weird\name`, '/', false},
			{"DotAnchor", "_lym/foo.md", ".", '\\', true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				names := []string{"_lym", ".lym"}
				if got := fabriccore.ConflictPathVisible(tt.path, tt.anchorRel, names, tt.separator); got != tt.want {
					t.Errorf("ConflictPathVisible(%q, %q, %v, %q) = %v; want %v", tt.path, tt.anchorRel, names, tt.separator, got, tt.want)
				}
			})
		}
	})
}
