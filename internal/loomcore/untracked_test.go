// untracked_test.go covers which untracked paths count as made after a run started, and which an id may pick.

package loomcore_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSplitUntracked_NeverOffersWhatWasThereBeforeTheRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		facts      loomcore.UntrackedFacts
		wantSince  []string
		wantBefore []string
	}{
		{
			"AFileIsSortedByTheStart",
			loomcore.UntrackedFacts{Files: []string{" ", "old"}, Collapsed: []string{" ", "old"}, AtStart: []string{"old"}},
			[]string{" "}, []string{"old"},
		},
		{
			"ANewDirectoryIsOnePath",
			loomcore.UntrackedFacts{Files: []string{"new/a", "new/b"}, Collapsed: []string{"new/", "odd\x01/"}},
			[]string{"new/", "odd\x01/"}, nil,
		},
		{
			"ADirectoryHoldingAnOldFileIsSplit",
			loomcore.UntrackedFacts{Files: []string{"mix/new", "mix/old"}, Collapsed: []string{"mix/"}, AtStart: []string{"mix/", "mix/old"}},
			[]string{"mix/new"}, []string{"mix/old"},
		},
		{
			"ADirectoryHoldingAnIgnoredFileIsSplit",
			loomcore.UntrackedFacts{Files: []string{"mix/new"}, Collapsed: []string{"mix/"}, Ignored: []string{"mix/.env"}},
			[]string{"mix/new"}, nil,
		},
		{
			"AnEmptyDirectoryFromBeforeIsNeverOffered",
			loomcore.UntrackedFacts{Collapsed: []string{"empty/"}, AtStart: []string{"empty/"}},
			nil, []string{"empty/"},
		},
		{
			"AnEmptyDirectoryBelowAnOldOneIsNeverOffered",
			loomcore.UntrackedFacts{Collapsed: []string{"old/n/"}, AtStart: []string{"old/", "old/f"}},
			nil, nil,
		},
		{
			// Git lists "mix/" as ignored beside the one ignored file it holds, and "build/" alone.
			"WhatWasIgnoredAtTheStartIsFromBefore",
			loomcore.UntrackedFacts{
				Files:          []string{".env", "build/out", "mix/.env", "mix/new"},
				Collapsed:      []string{".env", "build/", "mix/"},
				IgnoredAtStart: []string{".env", "build/", "mix/", "mix/.env"},
			},
			[]string{"mix/new"}, []string{".env", "build/out", "mix/.env"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			since, before := loomcore.SplitUntracked(tt.facts)
			var ids, paths []string
			for _, path := range since {
				ids = append(ids, path.ID)
				paths = append(paths, path.Path)
			}
			if !reflect.DeepEqual(paths, tt.wantSince) || !reflect.DeepEqual(before, tt.wantBefore) {
				t.Errorf("SplitUntracked() = %q, %q; want %q, %q", paths, before, tt.wantSince, tt.wantBefore)
			}
			if picked, err := loomcore.PickUntracked(since, append(ids, ids...)); err != nil || !reflect.DeepEqual(picked, since) {
				t.Errorf("PickUntracked(each id twice) = %v, %v; want %v", picked, err, since)
			}
			if picked, err := loomcore.PickUntracked(since, append(ids, "old")); err == nil {
				t.Errorf("PickUntracked(an id beside the list) = %v, nil; want a refusal", picked)
			}
		})
	}
}
