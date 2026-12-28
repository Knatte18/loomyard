// seed_test.go covers seed.go's two testable workers: writeSeed and parseSeedParams. Both perform
// no lymcwd.Resolve and no cwd read of their own (writeSeed's own doc comment), so this file drives
// them directly against a hand-built *lymcwd.Location, with no real git repository behind it, and
// stays Tier 1.

package shedcli

import (
	"errors"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWriteSeed_SucceedsWithNoSeedPresent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	loc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}

	if _, found, err := shedrun.ReadSeed(loc, "some-slug"); err != nil || found {
		t.Fatalf("precondition: ReadSeed = (found=%v, err=%v); want (false, nil)", found, err)
	}
	if err := writeSeed(loc, "some-slug", "tapestry", "llm", nil); err == nil {
		t.Error("writeSeed(driver=llm) = nil; want a refusal of the removed driver")
	}

	// loom, not batten: batten's own seed-location rule reaches a git worktree listing, which a
	// hand-built Location cannot answer and this untagged suite may not spawn.
	if err := writeSeed(loc, "some-slug", "tapestry", shedrun.DriverGo, nil); err != nil {
		t.Fatalf("writeSeed = %v; want nil", err)
	}

	seed, found, err := shedrun.ReadSeed(loc, "some-slug")
	if err != nil || !found {
		t.Fatalf("ReadSeed after writeSeed = (found=%v, err=%v); want (true, nil)", found, err)
	}
	if seed.Recipe != "tapestry" || seed.Driver != shedrun.DriverGo {
		t.Errorf("seed recipe, driver = %q, %q; want tapestry and %q", seed.Recipe, seed.Driver, shedrun.DriverGo)
	}
}

func TestWriteSeed_UnknownRecipeRefusesWithTheAvailableNames(t *testing.T) {
	tiergate.Require(t, 0)
	for _, recipe := range []string{"bogus-recipe", "loom"} {
		t.Run(recipe, func(t *testing.T) {
			loc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}

			err := writeSeed(loc, "some-slug", recipe, shedrun.DriverGo, nil)
			if err == nil {
				t.Fatalf("writeSeed(%q) = nil; want a refusal", recipe)
			}
			if !strings.Contains(err.Error(), "unknown recipe") {
				t.Errorf("writeSeed(%q) error = %q; want it to say unknown recipe", recipe, err.Error())
			}
			for _, name := range shedrun.RecipeNames() {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("writeSeed(%q) error = %q; want it to name recipe %q", recipe, err.Error(), name)
				}
			}
		})
	}
}

func TestWriteSeed_RecipeLocationRuleGatesTheWrite(t *testing.T) {
	tiergate.Require(t, 0)
	original := seedRules
	t.Cleanup(func() { seedRules = original })

	// A test-local rule keeps the assertions from degenerating into "is it spelled batten".
	// The real batten rule (prime only) needs a git worktree listing and is proven at the integration tier.
	refusal := errors.New("this recipe seeds from prime only")
	seedRules = map[string]func(*lymcwd.Location) error{
		shedrun.RecipeBatten: func(*lymcwd.Location) error { return refusal },
	}

	t.Run("RefusingRuleWritesNothing", func(t *testing.T) {
		loc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
		err := writeSeed(loc, "some-slug", shedrun.RecipeBatten, shedrun.DriverGo, nil)
		if !errors.Is(err, refusal) {
			t.Fatalf("writeSeed(batten) = %v; want the recipe's own refusal", err)
		}
		if _, found, readErr := shedrun.ReadSeed(loc, "some-slug"); readErr != nil || found {
			t.Errorf("ReadSeed after a refused write = (found=%v, err=%v); want (false, nil): a refused seed must leave nothing behind", found, readErr)
		}
	})

	t.Run("NilRuleWrites", func(t *testing.T) {
		loc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
		if err := writeSeed(loc, "some-slug", shedrun.RecipeTapestry, shedrun.DriverGo, nil); err != nil {
			t.Fatalf("writeSeed(loom) = %v; want nil", err)
		}
	})
}

func TestParseSeedParams(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		raw     []string
		want    map[string]string
		wantErr bool
	}{
		{"well-formed entries", []string{"slug=some-slug", "child_driver=go", "extra=a=b"}, map[string]string{"slug": "some-slug", "child_driver": "go", "extra": "a=b"}, false},
		{"NoEquals", []string{"no-equals-sign"}, nil, true},
		{"EmptyKey", []string{"=value"}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseSeedParams(tt.raw)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseSeedParams(%v) error = %v; want error = %v", tt.raw, err, tt.wantErr)
			}
			if !tt.wantErr && !maps.Equal(got, tt.want) {
				t.Errorf("parseSeedParams(%v) = %v; want exactly %v", tt.raw, got, tt.want)
			}
		})
	}
}

func TestWriteSeed_IdempotentAgainstAnIdenticalSeedAndRefusesADisagreeingOne(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	loc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
	params := map[string]string{"slug": "some-slug"}

	if err := writeSeed(loc, "some-slug", "tapestry", shedrun.DriverGo, params); err != nil {
		t.Fatalf("writeSeed (first) = %v; want nil", err)
	}
	if err := writeSeed(loc, "some-slug", "tapestry", shedrun.DriverGo, params); err != nil {
		t.Fatalf("writeSeed (second, identical) = %v; want nil -- idempotent", err)
	}
	if err := writeSeed(loc, "some-slug", "tapestry", shedrun.DriverGo, map[string]string{"parent": "main"}); err == nil {
		t.Fatal("writeSeed (disagreeing params) = nil; want a refusal")
	}
}

func TestWriteSeed_RefusesFabricsOwnCheckouts(t *testing.T) {
	tiergate.Require(t, 0)
	// A stray seed must never land in the Board checkout or a pair's other side: no run is driven from either.
	hub := t.TempDir()
	siblingName := filepath.Base(fabricengine.RecordsWorktree(&lymcwd.Location{HubPath: hub, WorktreeName: "pair", AnchorRel: "."}))
	tests := []struct {
		name         string
		worktreeName string
	}{
		{name: "BoardCheckout", worktreeName: fabriclayout.BoltDirName},
		{name: "PairSibling", worktreeName: siblingName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loc := &lymcwd.Location{HubPath: hub, WorktreeName: tt.worktreeName, AnchorRel: "."}
			err := writeSeed(loc, "a-run", shedrun.RecipeTapestry, shedrun.DriverGo, nil)
			if err == nil {
				t.Fatalf("writeSeed(%q) error = nil; want a refusal", tt.worktreeName)
			}
			if !strings.Contains(err.Error(), "way forward:") || !strings.Contains(err.Error(), "lym shed seed") {
				t.Errorf("writeSeed(%q) error = %q; want a way forward naming lym shed seed", tt.worktreeName, err.Error())
			}
			if _, found, readErr := shedrun.ReadSeed(loc, "a-run"); readErr != nil || found {
				t.Errorf("ReadSeed after a refused writeSeed = found %v, err %v; want no seed written", found, readErr)
			}
		})
	}
}
