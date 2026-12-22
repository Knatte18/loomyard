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

	failure := errors.New("cannot compare with origin")
	tests := []struct {
		name      string
		pair      fabriccore.DropLocalPair
		localOnly int
		countErr  error
		want      bool
		wantRead  bool
	}{
		{"PairAheadOfOriginIsActedOn", fabriccore.DropLocalPair{Slug: "task"}, 2, nil, true, true},
		{"PrimeIsSkipped", fabriccore.DropLocalPair{Prime: true, Slug: "task"}, 2, nil, false, false},
		{"AnotherSlugIsSkipped", fabriccore.DropLocalPair{Slug: "other"}, 2, nil, false, false},
		{"DetachedPairIsSkipped", fabriccore.DropLocalPair{Slug: "task", Detached: true}, 2, nil, false, false},
		{"PairWithNoLocalOnlyCommitIsSkipped", fabriccore.DropLocalPair{Slug: "task"}, 0, nil, false, true},
		{"CountErrorIsReturned", fabriccore.DropLocalPair{Slug: "task"}, 0, failure, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			read := false
			got, err := fabriccore.DropLocalActsOn(tt.pair, "task", func() (int, error) {
				read = true
				return tt.localOnly, tt.countErr
			})
			if !errors.Is(err, tt.countErr) {
				t.Fatalf("DropLocalActsOn() error = %v; want %v", err, tt.countErr)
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
