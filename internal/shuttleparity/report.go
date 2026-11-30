// report.go builds one seat's launch manifest on every engine, with the parity verdict.

package shuttleparity

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// ManifestReport is what each engine hands a session of one seat at launch, with the parity verdict.
type ManifestReport struct {
	// Seat is the seat's name.
	Seat string
	// Manifests holds each engine's launch manifest by engine name.
	Manifests map[string]shuttleengine.Manifest
	// Missing holds each compared item of the reference engine's manifest that the compared engine's lacks.
	Missing []shuttleengine.ManifestItem
	// Unmet names, by engine name, the requirements of each engine that cannot start the seat.
	Unmet map[string][]shuttleengine.Requirement
}

// Report prepares the seat of the catalog named name on every engine of engines and compares the launch manifests.
// It starts no session.
// The stand-in inputs and every run directory go under a temporary directory it removes before it returns.
// It therefore overwrites env.Dir.
func Report(env SeatEnv, name string, engines shuttleengine.EngineSet, cfg shuttleengine.Config) (ManifestReport, error) {
	return report(env, seatTables, name, engines, cfg)
}

// report is Report over the seats of tables.
func report(env SeatEnv, tables []seatTable, name string, engines shuttleengine.EngineSet, cfg shuttleengine.Config) (ManifestReport, error) {
	dir, err := lymtemp.MkdirTemp("shuttle-manifest-*")
	if err != nil {
		return ManifestReport{}, fmt.Errorf("shuttleparity: create the temporary directory: %w", err)
	}
	defer os.RemoveAll(dir)
	env.Dir = dir

	seats, failures := seatsOf(env, tables)
	seat, err := LookupSeat(seats, failures, name)
	if err != nil {
		return ManifestReport{}, err
	}
	specs := map[string]shuttleengine.Spec{}
	for _, engine := range engines.Names() {
		if specs[engine], err = seat.Specs(engine); err != nil {
			return ManifestReport{}, fmt.Errorf("shuttleparity: the spec of seat %q on engine %q: %w", name, engine, err)
		}
	}
	manifests, err := PrepareEach(engines, specs, cfg, env.StencilsDir, filepath.Join(dir, "runs"))
	if err != nil {
		return ManifestReport{}, err
	}

	unmet := map[string][]shuttleengine.Requirement{}
	for _, engineName := range engines.Names() {
		engine, err := engines.Lookup(engineName)
		if err != nil {
			return ManifestReport{}, fmt.Errorf("shuttleparity: %w", err)
		}
		if requirements := Unmet(engine, specs[engineName]); len(requirements) > 0 {
			unmet[engineName] = requirements
		}
	}
	return ManifestReport{Seat: name, Manifests: manifests, Missing: Compare(engines, manifests), Unmet: unmet}, nil
}

// LookupSeat returns the seat of seats named name.
// It refuses a name no seat holds.
// The refusal names the seats there are and each of failures, the builder errors that left their seats out of seats.
func LookupSeat(seats []Seat, failures []error, name string) (Seat, error) {
	var names []string
	for _, seat := range seats {
		if seat.Name == name {
			return seat, nil
		}
		names = append(names, seat.Name)
	}
	slices.Sort(names)
	refusal := fmt.Errorf("shuttleparity: no seat is named %q; way forward: name one of %s", name, strings.Join(names, ", "))
	if len(failures) > 0 {
		refusal = fmt.Errorf("%w; some builders failed, so their seats are not listed: %w", refusal, errors.Join(failures...))
	}
	return Seat{}, refusal
}
