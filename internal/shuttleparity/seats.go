// seats.go holds the seat catalog: one entry per production seat-table builder,
// and the launch spec each seat of a built table takes on a named engine.

package shuttleparity

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// SeatEnv is what the seat catalog builds its tables from.
type SeatEnv struct {
	// StencilsDir and SpecsDir are the told stencils and deployed-specs directories.
	StencilsDir string
	SpecsDir    string
	// Dir is the directory the stand-ins for a run's own inputs are written under; the caller removes it.
	Dir string
	// Registry resolves the builders' model-specs.
	Registry modelspec.Registry
	// Location is the worktree the tables are built for.
	Location *lymcwd.Location
	// Dirs locate the worktree's layered config.
	Dirs configengine.Dirs
	// Shortname, Slug and ParentName are the names the seats' agent names and parent directives are formed from.
	Shortname  string
	Slug       string
	ParentName string
}

// geometry returns the seat engine's geometry for a table whose seats run on engine.
func (env SeatEnv) geometry(engine string) seatengine.Geometry {
	return seatengine.Geometry{
		WorktreeRoot:  env.Location.WorktreePath(),
		AnchorPath:    env.Location.AnchorPath(),
		StencilsDir:   env.StencilsDir,
		DefaultEngine: engine,
		ParentName:    env.ParentName,
		Shortname:     env.Shortname,
		Slug:          env.Slug,
	}
}

// Seat is one seat of the catalog.
type Seat struct {
	// Name is the seat's strand role.
	Name string
	// Builder names the builder whose table holds the seat.
	Builder string
	// Specs returns the launch spec a fresh start gives the seat on engine.
	// The spec names the engine alone, with no model, effort or version.
	Specs func(engine string) (shuttleengine.Spec, error)
}

// seatTable is one entry of the seat catalog.
type seatTable struct {
	// Builder is the glyph of the production function that builds the tables.
	Builder string
	// Holders are the glyphs of the functions holding the literals the builder returns.
	// Those are its table literals and its seat literals that name a stencil.
	Holders []string
	// Build runs the builder on env's configuration and on stand-ins for a run's own inputs.
	Build func(env SeatEnv) ([]seatengine.Table, error)
}

// seatsOf builds every table of tables and returns one Seat per seat of each table that built.
// It returns beside them one error per builder that failed.
func seatsOf(env SeatEnv, tables []seatTable) ([]Seat, []error) {
	var seats []Seat
	var failures []error
	for _, entry := range tables {
		built, err := entry.Build(env)
		if err != nil {
			failures = append(failures, fmt.Errorf("shuttleparity: build the tables of %s: %w; way forward: fix the stand-in inputs that builder's seatTables entry's Build writes in internal/shuttleparity, since the builder ran on those stand-ins and not on a run's inputs", entry.Builder, err))
			continue
		}
		for _, table := range built {
			for _, seat := range table.Seats {
				seats = append(seats, Seat{
					Name:    seatengine.SeatRole(table.RolePrefix, seat.Name),
					Builder: entry.Builder,
					Specs:   seatSpecs(env, table, seat.Name),
				})
			}
		}
	}
	return seats, failures
}

// seatSpecs returns the function that gives the seat of table named name its launch spec on an engine.
// Every seat of the table is moved to that engine, with its model, effort and version cleared:
// a launch manifest records what a session is given rather than which model runs it,
// and each engine refuses another's model vocabulary.
func seatSpecs(env SeatEnv, table seatengine.Table, name string) func(string) (shuttleengine.Spec, error) {
	return func(engine string) (shuttleengine.Spec, error) {
		moved := table
		moved.Seats = slices.Clone(table.Seats)
		for i := range moved.Seats {
			moved.Seats[i].ModelChoice = shuttleengine.ModelChoice{Engine: engine}
		}
		specs, err := seatengine.Specs(env.geometry(engine), moved)
		if err != nil {
			return shuttleengine.Spec{}, fmt.Errorf("shuttleparity: %w", err)
		}
		return specs[name], nil
	}
}
