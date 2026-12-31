package shedrun

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWriteSeed_ReadSeed_RoundTrip(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		seed Seed
	}{
		{"go driver with params", Seed{Recipe: RecipeBatten, Driver: DriverGo, Params: map[string]string{"slug": "example"}}},
		{"a given start stamp is kept verbatim", Seed{Recipe: RecipeTapestry, Driver: DriverGo, StartedAt: "2026-01-02T03:04:05Z"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l := syntheticLocation(t)
			if err := WriteSeed(l, "self", tt.seed); err != nil {
				t.Fatalf("WriteSeed() = %v; want nil", err)
			}

			got, found, err := ReadSeed(l, "self")
			if err != nil {
				t.Fatalf("ReadSeed() error = %v; want nil", err)
			}
			if !found {
				t.Fatalf("ReadSeed() found = false; want true")
			}
			if got.Recipe != tt.seed.Recipe || got.Driver != tt.seed.Driver || got.Params["slug"] != tt.seed.Params["slug"] {
				t.Errorf("ReadSeed() = %+v; want %+v", got, tt.seed)
			}
			if tt.seed.StartedAt != "" {
				if got.StartedAt != tt.seed.StartedAt {
					t.Errorf("StartedAt = %q; want the given stamp %q", got.StartedAt, tt.seed.StartedAt)
				}
				return
			}
			started, err := time.Parse(time.RFC3339, got.StartedAt)
			if err != nil || started.IsZero() {
				t.Fatalf("StartedAt = %q (%v); want a parseable, non-zero stamp", got.StartedAt, err)
			}

			if err := WriteSeed(l, "self", tt.seed); err != nil {
				t.Fatalf("second WriteSeed() = %v; want nil", err)
			}
			again, _, err := ReadSeed(l, "self")
			if err != nil || again.StartedAt != got.StartedAt {
				t.Errorf("StartedAt after a second write = %q (%v); want the first stamp %q", again.StartedAt, err, got.StartedAt)
			}
		})
	}
}

func TestReadSeed_Absent(t *testing.T) {
	tiergate.Require(t, 0)
	l := syntheticLocation(t)

	got, found, err := ReadSeed(l, "self")
	if err != nil {
		t.Fatalf("ReadSeed() error = %v; want nil", err)
	}
	if found {
		t.Errorf("ReadSeed() found = true; want false")
	}
	if got.Recipe != "" || got.Driver != "" || len(got.Params) != 0 {
		t.Errorf("ReadSeed() = %+v; want zero value", got)
	}
}

func TestReadSeed_AnOlderSeedReadsAsGo(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		body string
	}{
		{"no driver", `{"recipe":"tapestry"}`},
		{"the removed llm driver", `{"recipe":"tapestry","driver":"llm"}`},
	}
	for _, tt := range tests {
		l := syntheticLocation(t)
		writeLegacySeedFile(t, l, tt.body)

		got, found, err := ReadSeed(l, "self")
		if err != nil || !found {
			t.Fatalf("ReadSeed() of a seed naming %s = (found=%v, err=%v); want (true, nil)", tt.name, found, err)
		}
		if got.Driver != DriverGo {
			t.Errorf("ReadSeed() of a seed naming %s: Driver = %q; want %q", tt.name, got.Driver, DriverGo)
		}
		if got.StartedAt != "" {
			t.Errorf("ReadSeed() of a seed naming %s: StartedAt = %q; want none for a seed written before the field existed", tt.name, got.StartedAt)
		}
		if err := WriteSeed(l, "self", Seed{Recipe: RecipeTapestry, Driver: DriverGo}); err != nil {
			t.Errorf("WriteSeed() over a seed naming %s = %v; want nil for the same recipe", tt.name, err)
		}
	}
}

func TestValidateDriver(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		driver  string
		wantErr bool
	}{
		{"go", DriverGo, false},
		{"unknown", "rust", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateDriver(tt.driver)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateDriver(%q) = %v; want error = %v", tt.driver, err, tt.wantErr)
			}
			if tt.wantErr && !strings.Contains(err.Error(), DriverGo) {
				t.Errorf("ValidateDriver(%q) error = %q; want it to name %q", tt.driver, err.Error(), DriverGo)
			}
		})
	}
}

func TestParseSeed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		data string
	}{
		{"unknown driver", `{"recipe":"tapestry","driver":"rust"}`},
		{"empty params key", `{"recipe":"tapestry","driver":"go","params":{"":"v"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ParseSeed([]byte(tt.data)); err == nil {
				t.Errorf("ParseSeed(%s) = nil error; want an error", tt.data)
			}
		})
	}

	t.Run("a beam seed keeps the recipe it records", func(t *testing.T) {
		t.Parallel()
		seed, err := ParseSeed([]byte(`{"recipe":"beam"}`))
		if err != nil {
			t.Fatalf("ParseSeed(beam seed) error = %v; want nil", err)
		}
		if seed.Recipe != "beam" {
			t.Errorf("ParseSeed(beam seed).Recipe = %q; want %q", seed.Recipe, "beam")
		}
	})

	t.Run("a seed of the arras recipe's former name reads as arras", func(t *testing.T) {
		t.Parallel()
		seed, err := ParseSeed([]byte(`{"recipe":"jacquard","driver":"go"}`))
		if err != nil {
			t.Fatalf("ParseSeed(jacquard seed) error = %v; want nil", err)
		}
		if seed.Recipe != "arras" {
			t.Errorf("ParseSeed(jacquard seed).Recipe = %q; want %q", seed.Recipe, "arras")
		}
	})
}

func TestValidateRecipe(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		recipe  string
		wantErr bool
	}{
		{"tapestry", RecipeTapestry, false},
		{"motif", RecipeMotif, false},
		{"batten", RecipeBatten, false},
		{"darn", RecipeDarn, false},
		{"pawl", RecipePawl, false},
		{"sampler", RecipeSampler, false},
		{"raddle", RecipeRaddle, false},
		{"former beam name", "beam", true},
		{"former loom name", "loom", true},
		{"arras", RecipeArras, false},
		{"unknown", "someday", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateRecipe(tt.recipe)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateRecipe(%q) = %v; want error = %v", tt.recipe, err, tt.wantErr)
			}
			if !tt.wantErr {
				return
			}
			for _, want := range []string{"unknown recipe", RecipeTapestry, RecipeMotif} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("ValidateRecipe(%q) error = %q; want it to contain %q", tt.recipe, err.Error(), want)
				}
			}
		})
	}
}

//testtiming:keep pins the sorted order of the recipe vocabulary, which its covering test does not
func TestRecipeNames(t *testing.T) {
	tiergate.Require(t, 0)
	got := RecipeNames()
	want := []string{RecipeArras, RecipeBatten, RecipeDarn, RecipeHardener, RecipeMotif, RecipePawl, RecipeRaddle, RecipeSampler, RecipeTapestry}
	if len(got) != len(want) {
		t.Fatalf("RecipeNames() = %v; want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("RecipeNames()[%d] = %q; want %q", i, got[i], want[i])
		}
	}
}

// writeLegacySeedFile creates l's self run directory holding raw seed.json bytes.
func writeLegacySeedFile(t *testing.T, l *lymcwd.Location, body string) {
	t.Helper()
	if err := os.MkdirAll(RunDir(l, "self"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(SeedFile(l, "self"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSeed_UnknownKey(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	l := syntheticLocation(t)
	body := `{"recipe":"tapestry","driver":"go","parent":"ab:hub","future":{"x":1}}`
	writeLegacySeedFile(t, l, body)

	got, found, err := ReadSeed(l, "self")
	if err != nil || !found {
		t.Fatalf("ReadSeed() = (found=%v, err=%v); want (true, nil)", found, err)
	}
	if got.Recipe != RecipeTapestry || got.Driver != DriverGo {
		t.Errorf("ReadSeed() = %+v; want recipe %q and driver %q decoded", got, RecipeTapestry, DriverGo)
	}

	if err := WriteSeed(l, "self", Seed{Recipe: RecipeTapestry, Driver: DriverGo}); err != nil {
		t.Fatalf("WriteSeed() = %v; want nil against an agreeing seed", err)
	}
	data, err := os.ReadFile(SeedFile(l, "self"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != body {
		t.Errorf("seed.json = %s; want it left as %s", data, body)
	}
}

func TestWriteSeed_RefusesDisagreeingSeed(t *testing.T) {
	tiergate.Require(t, 0)
	l := syntheticLocation(t)
	first := Seed{Recipe: RecipeTapestry, Driver: DriverGo}
	second := Seed{Recipe: RecipeBatten, Driver: DriverGo}

	if err := WriteSeed(l, "self", first); err != nil {
		t.Fatalf("WriteSeed() first call error = %v; want nil", err)
	}

	err := WriteSeed(l, "self", second)
	if err == nil {
		t.Fatalf("WriteSeed() second disagreeing call error = nil; want refusal")
	}
	if !errors.Is(err, ErrDisagreeingSeed) {
		t.Errorf("WriteSeed() error = %v; want it to wrap ErrDisagreeingSeed, so a caller can route it to a recoverable verdict rather than treating it as a mechanism failure", err)
	}
	if !strings.Contains(err.Error(), RecipeTapestry) || !strings.Contains(err.Error(), RecipeBatten) {
		t.Errorf("WriteSeed() error = %q; want it to name both the existing (%q) and incoming (%q) recipe", err.Error(), RecipeTapestry, RecipeBatten)
	}
	if !strings.Contains(err.Error(), "way forward:") || !strings.Contains(err.Error(), "lym loom status self") {
		t.Errorf("WriteSeed() error = %q; want a way forward naming lym loom status for the run", err.Error())
	}

	// The way forward taken: driving the existing seed means re-writing it unchanged, which is idempotent.
	if err := WriteSeed(l, "self", first); err != nil {
		t.Errorf("WriteSeed() re-asserting the existing seed = %v; want nil", err)
	}
	if err := WriteSeed(l, "other-run", second); err != nil {
		t.Errorf("WriteSeed() under a different run-id = %v; want nil", err)
	}

	withSlug := Seed{Recipe: RecipeTapestry, Driver: DriverGo, Params: map[string]string{"slug": "a"}}
	if err := WriteSeed(l, "params-run", withSlug); err != nil {
		t.Fatalf("WriteSeed() with params error = %v; want nil", err)
	}
	for name, incoming := range map[string]Seed{
		"fewer params":  {Recipe: RecipeTapestry, Driver: DriverGo},
		"changed value": {Recipe: RecipeTapestry, Driver: DriverGo, Params: map[string]string{"slug": "b"}},
	} {
		if err := WriteSeed(l, "params-run", incoming); !errors.Is(err, ErrDisagreeingSeed) {
			t.Errorf("WriteSeed() with %s error = %v; want it to wrap ErrDisagreeingSeed", name, err)
		}
	}

	// One round may miss an unlocked check and write, so the writers race over many runs.
	const rounds, writers = 50, 8
	for round := range rounds {
		runID := fmt.Sprintf("raced-run-%d", round)
		start, errs := make(chan struct{}), make(chan error, writers)
		for writer := range writers {
			go func() {
				<-start
				errs <- WriteSeed(l, runID, Seed{Recipe: RecipeTapestry, Driver: DriverGo, Params: map[string]string{"writer": strconv.Itoa(writer)}})
			}()
		}
		close(start)
		written := 0
		for range writers {
			switch err := <-errs; {
			case err == nil:
				written++
			case !errors.Is(err, ErrDisagreeingSeed):
				t.Errorf("concurrent WriteSeed(%s) = %v; want nil or a refusal wrapping ErrDisagreeingSeed", runID, err)
			}
		}
		if written != 1 {
			t.Fatalf("%d of %d concurrent writers of disagreeing seeds for %s succeeded; want exactly one", written, writers, runID)
		}
	}
}

func TestList(t *testing.T) {
	tiergate.Require(t, 0)
	l := syntheticLocation(t)

	if err := WriteSeed(l, "b-run", Seed{Recipe: RecipeTapestry, Driver: DriverGo}); err != nil {
		t.Fatalf("WriteSeed() error = %v", err)
	}
	if err := WriteSeed(l, "a-run", Seed{Recipe: RecipeBatten, Driver: DriverGo}); err != nil {
		t.Fatalf("WriteSeed() error = %v", err)
	}

	noSeedDir := RunDir(l, "no-seed-run")
	if err := os.MkdirAll(noSeedDir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}

	unreadableDir := RunDir(l, "unreadable-run")
	if err := os.MkdirAll(unreadableDir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	unreadableSeed := filepath.Join(unreadableDir, "seed.json")
	if err := os.WriteFile(unreadableSeed, []byte(`{"recipe":"tapestry"}`), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	permkit.Chmod(t, unreadableSeed, 0o000)

	got, err := List(l)
	if err != nil {
		t.Fatalf("List() error = %v; want nil", err)
	}
	want := []string{"a-run", "b-run"}
	if len(got) != len(want) {
		t.Fatalf("List() = %v; want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("List()[%d] = %q; want %q", i, got[i], want[i])
		}
	}
}

func TestList_MissingParentDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	l := syntheticLocation(t)

	got, err := List(l)
	if err != nil {
		t.Fatalf("List() error = %v; want nil", err)
	}
	if len(got) != 0 {
		t.Errorf("List() = %v; want empty slice", got)
	}
}

func TestMissingSeedMessage(t *testing.T) {
	tiergate.Require(t, 0)
	got := MissingSeedMessage("lym batten step", "example-run", []string{"b-run", "a-run"}, "seed a run first")
	if !strings.Contains(got, "example-run") {
		t.Errorf("MissingSeedMessage() = %q; want it to name the addressed run-id", got)
	}
	if !strings.Contains(got, "a-run") || !strings.Contains(got, "b-run") {
		t.Errorf("MissingSeedMessage() = %q; want it to list the existing runs", got)
	}
	if strings.Index(got, "a-run") > strings.Index(got, "b-run") {
		t.Errorf("MissingSeedMessage() = %q; want existing runs sorted", got)
	}
	if !strings.Contains(got, "seed a run first") {
		t.Errorf("MissingSeedMessage() = %q; want it to close with the remedy", got)
	}
}

func TestMissingSeedMessage_EmptyListing(t *testing.T) {
	tiergate.Require(t, 0)
	got := MissingSeedMessage("lym batten step", "example-run", nil, "seed a run first")
	if !strings.Contains(got, "no run is seeded yet") {
		t.Errorf("MissingSeedMessage() = %q; want it to say plainly that no run is seeded yet", got)
	}
}
