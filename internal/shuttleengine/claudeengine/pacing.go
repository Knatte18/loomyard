// pacing.go declares claude.pacing, the settings the account forecast, admission and pick read.
// It resolves them for one engine from its hub's layers or, for an engine told none, from the template.

package claudeengine

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// The claude.yaml keys of the pacing block and of the units under it that a refusal names.
const (
	pacingKey               = "pacing"
	pacingFiveHourTargetKey = pacingKey + ".five_hour_target"
	pacingOrchReserveKey    = pacingKey + ".orch_reserve"
	pacingRateSpanKey       = pacingKey + ".rate_span"
	pacingMinimumKey        = pacingKey + ".minimum_active_time"
	pacingFallbackCapKey    = pacingKey + ".fallback_cap"
	pacingFallbackFromKey   = pacingKey + ".fallback_from"
	pacingHorizonKey        = pacingKey + ".horizon"
	pacingWeightsKey        = pacingKey + ".weights"
)

// retiredPacingTargetKey is the retired claude.yaml key of the one target every window's forecast was held to.
const retiredPacingTargetKey = pacingKey + ".target"

// PacingConfig is claude.pacing as written: the forecast that orders an auto pick and admits a session to an account.
// Every value is a machine property, so each hub's machine layer sets its own.
type PacingConfig struct {
	// Enabled switches the forecast; off, every account admits and a pick orders the accounts by room alone.
	Enabled bool `yaml:"enabled"`
	// FiveHourTarget is the percentage the five-hour window's forecast may not pass for an account to admit one more session.
	// It sits close to the limit and bounds the forecast over the horizon only.
	// Sessions admitted early keep burning past it and can take the window to its limit before the reset.
	FiveHourTarget float64 `yaml:"five_hour_target"`
	// OrchReserve is the least seven-day percentage past which an account the hub's orchs run on is kept for them.
	// The account is kept past the higher of it and 100 less the room the orch sessions on it are forecast to need.
	// That room is their measured rate times the time to the seven-day reset, so it shrinks as the reset nears.
	// With no orch rate measured it alone decides.
	// A task session takes a kept account only when no other logged-in account admits the session.
	OrchReserve float64 `yaml:"orch_reserve"`
	// RateSpan is how far back the measured rates reach, a Go duration no longer than the samples are kept.
	RateSpan string `yaml:"rate_span"`
	// MinimumActiveTime is the least summed active time of a key's launches within the rate span for the key to give a rate.
	MinimumActiveTime string `yaml:"minimum_active_time"`
	// FallbackCap is the most active launches and open reservations an account with no measured rate admits.
	// It holds only while the account's five-hour reading is live and used to at least FallbackFrom.
	FallbackCap int `yaml:"fallback_cap"`
	// FallbackFrom is the five-hour percentage used from which FallbackCap holds an account with no measured rate.
	// Below it the window has room for sessions whose rate is not measured yet, so the forecast alone bounds the account;
	// a window just after its reset is the common case.
	// At 0 the cap holds at any use.
	FallbackFrom float64 `yaml:"fallback_from"`
	// Horizon is how far ahead a window's forecast reaches, capped at the window's reset.
	// Shorter than the five-hour window, it front-loads that window:
	// early on the forecast counts only the burn up to the horizon, and it reaches the reset only near the window's end.
	Horizon string `yaml:"horizon"`
	// Weights maps each pick factor's name to its weight in the pick's total.
	Weights map[string]float64 `yaml:"weights"`
}

// pacingSettings is claude.pacing resolved for use.
type pacingSettings struct {
	enabled           bool
	fiveHourTarget    float64
	orchReserve       float64
	rateSpan          time.Duration
	minimumActiveTime time.Duration
	fallbackCap       int
	fallbackFrom      float64
	horizon           time.Duration
	weights           map[string]float64
}

// resolvePacing checks the written pacing block and resolves it.
// It refuses a five-hour target or an orch reserve outside (0, 100], and a fallback cap below 1.
// It refuses a fallback threshold outside [0, 100].
// It refuses a duration that does not parse or is not positive, and a weight naming no pick factor.
// It refuses a rate span longer than the samples are kept, naming the key and that limit.
func resolvePacing(written PacingConfig) (pacingSettings, error) {
	settings := pacingSettings{
		enabled: written.Enabled, fiveHourTarget: written.FiveHourTarget, orchReserve: written.OrchReserve,
		fallbackCap: written.FallbackCap, fallbackFrom: written.FallbackFrom, weights: written.Weights,
	}
	if written.FiveHourTarget <= 0 || written.FiveHourTarget > 100 {
		return pacingSettings{}, pacingRefusal(pacingFiveHourTargetKey, fmt.Sprintf("is %g, outside 0 to 100", written.FiveHourTarget), "95")
	}
	if written.OrchReserve <= 0 || written.OrchReserve > 100 {
		return pacingSettings{}, pacingRefusal(pacingOrchReserveKey, fmt.Sprintf("is %g, outside 0 to 100", written.OrchReserve), "85")
	}
	if written.FallbackCap < 1 {
		return pacingSettings{}, pacingRefusal(pacingFallbackCapKey, fmt.Sprintf("is %d, below 1", written.FallbackCap), "2")
	}
	if !(written.FallbackFrom >= 0 && written.FallbackFrom <= 100) {
		return pacingSettings{}, pacingRefusal(pacingFallbackFromKey, fmt.Sprintf("is %g, outside 0 to 100", written.FallbackFrom), "50")
	}
	for _, duration := range []struct {
		key, text, example string
		into               *time.Duration
	}{
		{pacingRateSpanKey, written.RateSpan, "1h", &settings.rateSpan},
		{pacingMinimumKey, written.MinimumActiveTime, "15m", &settings.minimumActiveTime},
		{pacingHorizonKey, written.Horizon, "1h", &settings.horizon},
	} {
		parsed, err := time.ParseDuration(duration.text)
		if err != nil || parsed <= 0 {
			return pacingSettings{}, pacingRefusal(duration.key, fmt.Sprintf("is %q, which is no positive Go duration", duration.text), duration.example)
		}
		*duration.into = parsed
	}
	if settings.rateSpan > ledgerPruneAge {
		return pacingSettings{}, pacingRefusal(pacingRateSpanKey,
			fmt.Sprintf("is %s, over the %s the samples it measures are kept", settings.rateSpan, ledgerPruneAge), "1h")
	}
	factors := pickFactorNames()
	for name := range written.Weights {
		if !slices.Contains(factors, name) {
			return pacingSettings{}, configengine.MarkInvalid(fmt.Errorf("%s names %q, which is no pick factor; way forward: weigh only %s with `lym config claude --layer machine --set %s.<factor>=<weight>`",
				keyName(pacingWeightsKey), name, strings.Join(factors, ", "), pacingWeightsKey))
		}
	}
	return settings, nil
}

// pacingRefusal refuses the pacing unit at key, whose value fault describes, naming a valid example value.
func pacingRefusal(key, fault, example string) error {
	return configengine.MarkInvalid(fmt.Errorf("%s %s; way forward: set it with `lym config claude --layer machine --set %s=%s`",
		keyName(key), fault, key, example))
}

// pacing returns the pacing settings the engine's picks and admissions apply.
// An engine told a hub's directories reads them from the hub's layers, so each hub applies its own machine values;
// an engine told none reads the template's.
func (c *Claude) pacing() (pacingSettings, error) {
	written, err := c.pacingConfig()
	if err != nil {
		return pacingSettings{}, err
	}
	settings, err := resolvePacing(written)
	if err != nil {
		return pacingSettings{}, fmt.Errorf("claudeengine: %w", err)
	}
	return settings, nil
}

// pacingConfig returns the written pacing block from the engine's layers, or from the template for an engine told none.
func (c *Claude) pacingConfig() (PacingConfig, error) {
	if c.dirs.Board == "" && c.dirs.Anchor == "" {
		var template struct {
			Pacing PacingConfig `yaml:"pacing"`
		}
		if err := yaml.Unmarshal([]byte(configTemplate), &template); err != nil {
			return PacingConfig{}, fmt.Errorf("claudeengine: read the pacing block of claude.yaml's template: %w", err)
		}
		return template.Pacing, nil
	}
	claude, err := loadConfigOrRefuse(c.dirs)
	if err != nil {
		return PacingConfig{}, err
	}
	return claude.Pacing, nil
}
