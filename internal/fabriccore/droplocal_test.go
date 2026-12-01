// droplocal_test.go tests which branch pairs a local drop acts on.

package fabriccore_test

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDropLocalActsOn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		pair      fabriccore.DropLocalPair
		localOnly int
		want      bool
		wantRead  bool
	}{
		{"PairAheadOfOriginIsActedOn", fabriccore.DropLocalPair{Slug: "task"}, 2, true, true},
		{"PrimeIsSkipped", fabriccore.DropLocalPair{Prime: true, Slug: "task"}, 2, false, false},
		{"AnotherSlugIsSkipped", fabriccore.DropLocalPair{Slug: "other"}, 2, false, false},
		{"DetachedPairIsSkipped", fabriccore.DropLocalPair{Slug: "task", Detached: true}, 2, false, false},
		{"PairWithNoLocalOnlyCommitIsSkipped", fabriccore.DropLocalPair{Slug: "task"}, 0, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			read := false
			got, err := fabriccore.DropLocalActsOn(tt.pair, "task", func() (int, error) {
				read = true
				return tt.localOnly, nil
			})
			if err != nil {
				t.Fatalf("DropLocalActsOn() error = %v; want nil", err)
			}
			if got != tt.want {
				t.Errorf("DropLocalActsOn() = %v; want %v", got, tt.want)
			}
			if read != tt.wantRead {
				t.Errorf("DropLocalActsOn() counted local-only commits = %v; want %v", read, tt.wantRead)
			}
		})
	}
}

func TestDropLocalActsOn_CountErrorIsReturned(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failure := errors.New("cannot compare with origin")
	got, err := fabriccore.DropLocalActsOn(fabriccore.DropLocalPair{Slug: "task"}, "task", func() (int, error) {
		return 0, failure
	})
	if !errors.Is(err, failure) {
		t.Errorf("DropLocalActsOn() error = %v; want %v", err, failure)
	}
	if got {
		t.Errorf("DropLocalActsOn() = true; want false")
	}
}
