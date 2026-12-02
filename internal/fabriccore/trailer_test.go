// trailer_test.go tests the rules of the commit trailers.

package fabriccore_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTrailerRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// A one-line subject is never a trailer block, even one shaped like a trailer:
	// joining it would fold the trailer into the subject and pollute `git log --oneline`.
	t.Run("AppendWarpSHA", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name, message, want string
		}{
			{"TrailerShapedSubject", "webster: record-batch 01 done", "webster: record-batch 01 done\n\nWarp-SHA: abc123"},
			{"PlainSubject", "weft sync", "weft sync\n\nWarp-SHA: abc123"},
			{"BodyParagraphs", "docs: sync\n\nExplains why\nover two lines.", "docs: sync\n\nExplains why\nover two lines.\n\nWarp-SHA: abc123"},
			{"JoinsATrailerBlock", "docs: sync\n\nCo-authored-by: Someone <someone@example.com>", "docs: sync\n\nCo-authored-by: Someone <someone@example.com>\nWarp-SHA: abc123"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got := fabriccore.AppendWarpSHATrailer(tt.message, "abc123")
				if got != tt.want {
					t.Errorf("AppendWarpSHATrailer(%q) = %q; want %q", tt.message, got, tt.want)
				}
				if sha, ok := fabriccore.TrailerValue(got, fabriclayout.WarpSHATrailerKey); !ok || sha != "abc123" {
					t.Errorf("TrailerValue(%q) = (%q, %v); want (\"abc123\", true)", got, sha, ok)
				}
			})
		}
	})

	t.Run("Value", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name, message, want string
			wantOK              bool
		}{
			{"Absent", "docs: sync\n\nCo-authored-by: Someone <someone@example.com>", "", false},
			{"TheLastOfSeveralWins", "docs: sync\n\nWarp-SHA: first000\nWarp-SHA: second111", "second111", true},
			{"SurroundingWhitespaceIsTolerated", "docs: sync\n\n  Warp-SHA:   abc123   ", "abc123", true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, ok := fabriccore.TrailerValue(tt.message, fabriclayout.WarpSHATrailerKey)
				if got != tt.want || ok != tt.wantOK {
					t.Errorf("TrailerValue(%q) = (%q, %v); want (%q, %v)", tt.message, got, ok, tt.want, tt.wantOK)
				}
			})
		}
	})

	t.Run("AppendSnapshots", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name, message string
			tags          []string
			want          string
			wantBadTag    string
		}{
			{"OneTag", "weft sync", []string{"build-42"}, "weft sync\n\nSnapshot: build-42", ""},
			{"TagsInOrder", "weft sync", []string{"build-42", "release-1.0", "nightly"}, "weft sync\n\nSnapshot: build-42\nSnapshot: release-1.0\nSnapshot: nightly", ""},
			{"NoTagsLeaveTheMessage", "weft sync\n\nWarp-SHA: abc123", nil, "weft sync\n\nWarp-SHA: abc123", ""},
			{"BesideAWarpSHA", "weft sync\n\nWarp-SHA: abc123", []string{"build-42"}, "weft sync\n\nWarp-SHA: abc123\nSnapshot: build-42", ""},
			{"Empty", "weft sync", []string{""}, "", ""},
			{"Newline", "weft sync", []string{"build\n42"}, "", "build\n42"},
			{"Space", "weft sync", []string{"build 42"}, "", "build 42"},
			{"AValidTagBeforeAnInvalidOne", "weft sync", []string{"build-42", "bad:tag"}, "", "bad:tag"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, err := fabriccore.AppendSnapshotTrailers(tt.message, tt.tags)
				if got != tt.want {
					t.Errorf("AppendSnapshotTrailers(%q, %q) = %q; want %q", tt.message, tt.tags, got, tt.want)
				}
				// Every refused row wants no message at all.
				if tt.want != "" {
					if err != nil {
						t.Errorf("AppendSnapshotTrailers(%q, %q) error = %v; want nil", tt.message, tt.tags, err)
					}
					return
				}
				var invalid *fabriccore.ErrInvalidSnapshotTag
				if !errors.As(err, &invalid) || invalid.Tag != tt.wantBadTag {
					t.Errorf("AppendSnapshotTrailers(%q, %q) error = %v; want *ErrInvalidSnapshotTag naming %q", tt.message, tt.tags, err, tt.wantBadTag)
				}
			})
		}

		const wantText = `fabricengine: invalid snapshot tag "bad tag": must match ^[A-Za-z0-9._-]+$`
		if got := (&fabriccore.ErrInvalidSnapshotTag{Tag: "bad tag"}).Error(); got != wantText {
			t.Errorf("ErrInvalidSnapshotTag.Error() = %q; want %q", got, wantText)
		}
	})

	t.Run("Validate", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			trailer fabriclayout.Trailer
			want    string
		}{
			{"Valid", fabriclayout.Trailer{Key: "Run-Transition", Value: "run-1"}, ""},
			{"KeyOutsideTheCharset", fabriclayout.Trailer{Key: "Bad Key", Value: "run-1"}, `fabricengine: invalid trailer key "Bad Key": must match ^[A-Za-z][A-Za-z0-9-]*$`},
			{"BlankValue", fabriclayout.Trailer{Key: "Run-Transition", Value: " "}, `fabricengine: invalid value " " for trailer "Run-Transition": must be non-empty and hold no line break`},
			{"ValueSpanningLines", fabriclayout.Trailer{Key: "Run-Transition", Value: "run-1\nInjected: x"}, `fabricengine: invalid value "run-1\nInjected: x" for trailer "Run-Transition": must be non-empty and hold no line break`},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got := ""
				if err := fabriccore.ValidateTrailer(tt.trailer); err != nil {
					got = err.Error()
				}
				if got != tt.want {
					t.Errorf("ValidateTrailer(%+v) error = %q; want %q", tt.trailer, got, tt.want)
				}
			})
		}
	})

	t.Run("ScanRecord", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name              string
			weftSHA           string
			warpValues        []string
			snapshotValues    []string
			wantWeft, wantSHA string
			wantTags          []string
			wantOK            bool
		}{
			{"NoSnapshotField", "abc123", []string{"def456"}, nil, "abc123", "def456", nil, true},
			{"OneTag", "abc123", []string{"def456"}, []string{"raddle"}, "abc123", "def456", []string{"raddle"}, true},
			{"SeveralTags", "abc123", []string{"def456"}, []string{"raddle", "trace"}, "abc123", "def456", []string{"raddle", "trace"}, true},
			{"NoWarpSHAIsSkipped", "abc123", nil, []string{"raddle"}, "", "", nil, false},
			{"EmptyRecord", "", nil, nil, "", "", nil, false},
			{"TheLastWarpSHAWins", "abc123", []string{"first000", "def456"}, nil, "abc123", "def456", nil, true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				weft, warp, tags, ok := fabriccore.WarpSHATrailerOfCommit(tt.weftSHA, tt.warpValues, tt.snapshotValues)
				if weft != tt.wantWeft || warp != tt.wantSHA || !reflect.DeepEqual(tags, tt.wantTags) || ok != tt.wantOK {
					t.Errorf("WarpSHATrailerOfCommit(%q, %q, %q) = (%q, %q, %q, %v); want (%q, %q, %q, %v)",
						tt.weftSHA, tt.warpValues, tt.snapshotValues, weft, warp, tags, ok, tt.wantWeft, tt.wantSHA, tt.wantTags, tt.wantOK)
				}
			})
		}
	})
}
