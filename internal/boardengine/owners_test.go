// owners_test.go tests the owner records of a board.json and the owner each entry reads as.

package boardengine

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBoard_EntryOwnedElsewhere(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	boardPath := t.TempDir()
	document := `{"version":1,"entries":[` +
		`{"id":0,"slug":"proj","title":"P","kind":"project","labels":["bug"],"beam":true,"owner_machine":"elsewhere-machine"},` +
		`{"id":1,"slug":"held","title":"H","kind":"task","labels":["bug"],"project":"proj"}]}`
	if err := os.WriteFile(filepath.Join(boardPath, "board.json"), []byte(document), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
	parentOf := func(slug string) (string, error) {
		if slug == "held" {
			return "proj", nil
		}
		return "", nil
	}
	board := New(Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: []Label{{Name: "bug"}}, Labels: []Label{{Name: "undecided"}}, SkipGit: true, ParentOf: parentOf})
	here := machinename.Identity{Name: "neve"}

	tests := []struct {
		name    string
		slug    string
		project string
		want    bool
	}{
		{"AHeldEntryReadsItsEffectiveOwner", "held", "", true},
		{"ANewEntryReadsItsPayloadsProjectOwner", "fresh", "proj", true},
		{"ANewEntryWithNoProjectAndNoPrimeOwnerIsHere", "fresh", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := board.EntryOwnedElsewhere(tt.slug, tt.project, here)
			if err != nil {
				t.Fatalf("EntryOwnedElsewhere(%q, %q) error = %v; want nil", tt.slug, tt.project, err)
			}
			if got != tt.want {
				t.Errorf("EntryOwnedElsewhere(%q, %q) = %v; want %v", tt.slug, tt.project, got, tt.want)
			}
		})
	}
}

func TestOwnersEffective(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	errParent := errors.New("parent unreadable")
	parents := map[string]string{"child": "", "pair": "", "running": "", "member": "beam", "group": "beam", "grand": "group", "beam": "", "rooted": "", "rootedmember": "rooted", "ghostmember": "beam"}
	parentOf := func(slug string) (string, error) { return parents[slug], nil }
	failingParentOf := func(string) (string, error) { return "", errParent }

	entries := `"entries":[` +
		`{"id":0,"slug":"child","title":"c","kind":"task","labels":["bug"],"status":"idle"},` +
		`{"id":1,"slug":"pair","title":"p","kind":"task","labels":["bug"],"owner_machine":"stray"},` +
		`{"id":2,"slug":"beam","title":"b","kind":"project","labels":["bug"],"beam":true,"owner_machine":"box"},` +
		`{"id":3,"slug":"member","title":"m","kind":"task","labels":["bug"],"project":"beam"},` +
		`{"id":4,"slug":"group","title":"g","kind":"project","labels":["bug"],"project":"beam"},` +
		`{"id":5,"slug":"grand","title":"gr","kind":"task","labels":["bug"],"project":"group"},` +
		`{"id":6,"slug":"running","title":"r","kind":"task","labels":["bug"],"status":"` + RunStatus("running", "Implementer") + `"},` +
		`{"id":7,"slug":"rooted","title":"rd","kind":"project","labels":["bug"],"beam":true,"root_driven":true},` +
		`{"id":8,"slug":"rootedmember","title":"rm","kind":"task","labels":["bug"],"project":"rooted"}]`
	board := func(prime string) []byte {
		if prime == "" {
			return []byte(`{"version":1,` + entries + `}`)
		}
		return []byte(`{"version":1,"prime_owner":"` + prime + `",` + entries + `}`)
	}

	tests := []struct {
		name     string
		board    []byte
		slug     string
		parentOf func(string) (string, error)
		want     string
		wantErr  error
		parseErr bool
	}{
		{name: "EmptyBytesHoldNoEntry", board: nil, slug: "child", parentOf: parentOf, want: ""},
		{name: "UndecodableBytesReturnTheError", board: []byte(`{`), slug: "child", parentOf: parentOf, parseErr: true},
		{name: "RootTaskWithNoPrimeOwnerReadsAsNoOwner", board: board(""), slug: "child", parentOf: parentOf, want: ""},
		{name: "BeamOwnerHoldsOnABoardWithNoPrimeOwner", board: board(""), slug: "member", parentOf: parentOf, want: "box"},
		{name: "BeamReadsItsRecordedOwner", board: board("neve"), slug: "beam", parentOf: parentOf, want: "box"},
		{name: "RecordedTaskOwnerIsIgnored", board: board("neve"), slug: "pair", parentOf: parentOf, want: "neve"},
		{name: "RunHeldTaskWithNoOwnerReadsItsParentsOwner", board: board("neve"), slug: "running", parentOf: parentOf, want: "neve"},
		{name: "TaskWithNoBeamReadsThePrime", board: board("neve"), slug: "child", parentOf: parentOf, want: "neve"},
		{name: "TaskReadsItsBeamsOwner", board: board("neve"), slug: "member", parentOf: parentOf, want: "box"},
		{name: "GroupingProjectReadsItsParentsOwner", board: board("neve"), slug: "group", parentOf: parentOf, want: "box"},
		{name: "AbsentSlugReadsItsParentsOwner", board: board("neve"), slug: "ghostmember", parentOf: parentOf, want: "box"},
		{name: "ParentErrorIsReturned", board: board("neve"), slug: "child", parentOf: failingParentOf, wantErr: errParent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			owners, err := ParseOwners(tt.board)
			if tt.parseErr {
				if err == nil {
					t.Fatalf("ParseOwners(%q) error = nil; want an error", tt.board)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseOwners(%q) error = %v; want nil", tt.board, err)
			}
			got, err := owners.Effective(tt.slug, tt.parentOf)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Effective(%q) error = %v; want %v", tt.slug, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("Effective(%q) = %q; want %q", tt.slug, got, tt.want)
			}
		})
	}

	t.Run("AdoptSubject", func(t *testing.T) {
		t.Parallel()
		owners, err := ParseOwners(board("neve"))
		if err != nil {
			t.Fatalf("ParseOwners() error = %v; want nil", err)
		}
		subjects := []struct {
			name     string
			slug     string
			parentOf func(string) (string, error)
			want     string
			wantErr  error
		}{
			{"BeamIsItsOwnSubject", "beam", parentOf, "beam", nil},
			{"MemberThroughAGroupingProjectTakesItsBeam", "grand", parentOf, "beam", nil},
			{"RootTaskTakesRoot", "child", parentOf, RootSubject, nil},
			{"RootDrivenBeamUnderThePrimeTakesRoot", "rooted", parentOf, RootSubject, nil},
			{"TaskUnderARootDrivenBeamTakesRoot", "rootedmember", parentOf, RootSubject, nil},
			{"AbsentSlugUnderThePrimeTakesRoot", "ghost", parentOf, RootSubject, nil},
			{"AbsentSlugUnderABeamTakesItsBeam", "ghostmember", parentOf, "beam", nil},
			{"ParentErrorIsReturned", "child", failingParentOf, "", errParent},
		}
		for _, tt := range subjects {
			got, err := owners.AdoptSubject(tt.slug, tt.parentOf)
			if !errors.Is(err, tt.wantErr) || got != tt.want {
				t.Errorf("%s: AdoptSubject(%q) = (%q, %v); want (%q, %v)", tt.name, tt.slug, got, err, tt.want, tt.wantErr)
			}
		}
	})

	t.Run("ReadsProjectAndBeam", func(t *testing.T) {
		t.Parallel()
		owners, err := ParseOwners([]byte(`{"version":1,"entries":[` +
			`{"id":0,"slug":"beamer","title":"b","kind":"project","labels":["bug"],"beam":true,"owner_machine":"box","beam_color":"#7d2d6b"},` +
			`{"id":1,"slug":"grouping","title":"g","kind":"project","labels":["bug"]},` +
			`{"id":2,"slug":"work","title":"w","kind":"task","labels":["bug"]}]}`))
		if err != nil {
			t.Fatalf("ParseOwners() error = %v; want nil", err)
		}
		want := map[string]OwnerEntry{
			"beamer":   {Owner: "box", IsProject: true, Beam: true, BeamColor: "#7d2d6b"},
			"grouping": {IsProject: true},
			"work":     {IsTask: true},
		}
		for slug, entry := range want {
			if got := owners.Entries[slug]; got != entry {
				t.Errorf("Entries[%q] = %+v; want %+v", slug, got, entry)
			}
		}
	})

	t.Run("OwnershipOf", func(t *testing.T) {
		t.Parallel()
		// readsOnce answers the first read as parentOf does and fails every later one.
		readsOnce := func() func(string) (string, error) {
			read := false
			return func(slug string) (string, error) {
				if read {
					return "", errParent
				}
				read = true
				return parentOf(slug)
			}
		}
		here := machinename.Identity{ID: "id-neve", Name: "neve"}
		for _, tt := range []struct {
			name     string
			prime    string
			slug     string
			registry Registry
			parentOf func(string) (string, error)
			want     Ownership
			wantErr  error
		}{
			{name: "no recorded owner is no other machine", slug: "child", parentOf: parentOf},
			{name: "the empty slug reads the prime owned here", prime: "neve", parentOf: parentOf, want: Ownership{Owner: "neve"}},
			{name: "the empty slug reads the prime owned elsewhere", prime: "box", parentOf: parentOf, want: Ownership{Owner: "box", Subject: RootSubject, Elsewhere: true}},
			{name: "a member reads its beam", prime: "neve", slug: "member", parentOf: parentOf, want: Ownership{Owner: "box", Subject: "beam", Elsewhere: true}},
			{name: "a slug off the board is not here when the prime is elsewhere", prime: "box", slug: "ghost", parentOf: parentOf, want: Ownership{Owner: "box", Subject: RootSubject, Elsewhere: true}},
			{
				name: "a name another registered machine took over is elsewhere", prime: "neve", slug: "child", parentOf: parentOf,
				registry: Registry{"id-other": {Name: "neve"}}, want: Ownership{Owner: "neve", Subject: RootSubject, Elsewhere: true},
			},
			{name: "a slug owned here needs no adopt subject", prime: "neve", slug: "child", parentOf: readsOnce(), want: Ownership{Owner: "neve"}},
			{name: "an unread adopt subject is an error", prime: "box", slug: "child", parentOf: readsOnce(), wantErr: errParent},
			{name: "an unread owner is an error", prime: "neve", slug: "child", parentOf: failingParentOf, wantErr: errParent},
		} {
			owners, err := ParseOwners(board(tt.prime))
			if err != nil {
				t.Fatalf("ParseOwners() error = %v; want nil", err)
			}
			owners.Registry = tt.registry
			got, err := owners.OwnershipOf(tt.slug, here, tt.parentOf)
			if !errors.Is(err, tt.wantErr) || got != tt.want {
				t.Errorf("%s: OwnershipOf(%q) = %+v, %v; want %+v, %v", tt.name, tt.slug, got, err, tt.want, tt.wantErr)
			}
		}
	})
}
