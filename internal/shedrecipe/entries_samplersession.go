// entries_samplersession.go implements the SamplerSession registry entry,
// which builds the Sampler-Session row over Env.Sampler.

package shedrecipe

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// samplerSessionKeyWayForward is the way forward of a SamplerSession row that carries a config key.
const samplerSessionKeyWayForward = "way forward: remove the key; a SamplerSession row takes no config"

// samplerSessionEntry builds the producer of the "SamplerSession" registry row over Env.Sampler.
// The row takes no config key:
// the session's agent comes from the sampler module's settings, and its paths and seams from Env.Sampler.
// The two record paths of Env.Sampler must be absolute, and every seam of it but Watch non-nil.
// The built row runs the format step once it reports Done.
func samplerSessionEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	if err := configRejectUnknown(cfg); err != nil {
		return nil, fmt.Errorf("%w; row %q: %s", err, row.Name, samplerSessionKeyWayForward)
	}
	sampler := env.Sampler
	for _, path := range []struct{ field, value string }{
		{"Sampler.RecordPath", sampler.RecordPath},
		{"Sampler.RecordLockPath", sampler.RecordLockPath},
	} {
		if err := requireAbsRoot("SamplerSession", path.field, path.value); err != nil {
			return nil, err
		}
	}
	seams := []struct {
		field string
		seam  any
	}{
		{"Sampler.Spec", sampler.Spec},
		{"Sampler.Sessions", sampler.Sessions},
		{"Sampler.SessionLive", sampler.SessionLive},
		{"Sampler.RegisterSession", sampler.RegisterSession},
		{"Sampler.Stamp", sampler.Stamp},
		{"Sampler.DirtyPaths", sampler.DirtyPaths},
		{"Sampler.CheckRecord", sampler.CheckRecord},
		{"Sampler.MailAgent", sampler.MailAgent},
		{"Sampler.PauseCovered", sampler.PauseCovered},
		{"Sampler.Now", sampler.Now},
		{"Sampler.Sleep", sampler.Sleep},
	}
	for _, s := range seams {
		if err := requireSeam("SamplerSession", s.field, s.seam); err != nil {
			return nil, err
		}
	}
	return formatWhenDone(loomshed.NewSamplerSession(row.Name, sampler), row, env), nil
}
