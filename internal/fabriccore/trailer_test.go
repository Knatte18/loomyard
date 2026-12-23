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
			{"TagsInOrderBesideAWarpSHA", "weft sync\n\nWarp-SHA: abc123", []string{"build-42", "nightly"},
				"weft sync\n\nWarp-SHA: abc123\nSnapshot: build-42\nSnapshot: nightly", ""},
			{"AValidTagBeforeOneSpanningLines", "weft sync", []string{"build-42", "build\n42"}, "", "build\n42"},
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
	})

	t.Run("Validate", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			trailer fabriclayout.Trailer
			valid   bool
		}{
			{"Valid", fabriclayout.Trailer{Key: "Run-Transition", Value: "run-1"}, true},
			{"KeyOutsideTheCharset", fabriclayout.Trailer{Key: "Bad Key", Value: "run-1"}, false},
			{"BlankValue", fabriclayout.Trailer{Key: "Run-Transition", Value: " "}, false},
			{"ValueSpanningLines", fabriclayout.Trailer{Key: "Run-Transition", Value: "run-1\nInjected: x"}, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if err := fabriccore.ValidateTrailer(tt.trailer); (err == nil) != tt.valid {
					t.Errorf("ValidateTrailer(%+v) error = %v; want valid %v", tt.trailer, err, tt.valid)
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
			{"SeveralTags", "abc123", []string{"def456"}, []string{"raddle", "trace"}, "abc123", "def456", []string{"raddle", "trace"}, true},
			{"NoWarpSHAIsSkipped", "abc123", nil, []string{"raddle"}, "", "", nil, false},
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
