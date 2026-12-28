// entries_pawl.go holds the Constructors of the pawl recipe's Go producers, each built over Env.Pawl.

package shedrecipe

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// beamUpEntry is the Constructor for the "BeamUp" registry row.
// It rejects every config key and requires the Env.Pawl fields Beam-Up uses.
// It returns the Beam-Up producer over Env.Pawl.
func beamUpEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	if err := configRejectUnknown(cfg); err != nil {
		return nil, err
	}
	producer, err := pawlengine.NewBeamUp(row.Name, env.Pawl)
	if err != nil {
		return nil, fmt.Errorf("shedrecipe: BeamUp: Env.Pawl: %w", err)
	}
	return producer, nil
}

// beamAwaitEntry is the Constructor for the "BeamAwait" registry row.
// It rejects every config key and requires the Env.Pawl fields Beam-Await uses.
// It returns the Beam-Await producer over Env.Pawl.
func beamAwaitEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	if err := configRejectUnknown(cfg); err != nil {
		return nil, err
	}
	producer, err := pawlengine.NewBeamAwait(row.Name, env.Pawl)
	if err != nil {
		return nil, fmt.Errorf("shedrecipe: BeamAwait: Env.Pawl: %w", err)
	}
	return producer, nil
}

// beamDownEntry is the Constructor for the "BeamDown" registry row.
// It rejects every config key and requires Env.Pawl.Down.
// It returns the Beam-Down producer over Env.Pawl.
func beamDownEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	if err := configRejectUnknown(cfg); err != nil {
		return nil, err
	}
	producer, err := pawlengine.NewBeamDown(row.Name, env.Pawl)
	if err != nil {
		return nil, fmt.Errorf("shedrecipe: BeamDown: Env.Pawl: %w", err)
	}
	return producer, nil
}
