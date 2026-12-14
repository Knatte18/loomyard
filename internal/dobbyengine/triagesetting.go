// triagesetting.go reads the per-task beam settings that decide which notes the triage covers.
// They also decide when it lists them.
// The settings are beam.triage_cadence, beam.triage_types and beam.triage_quiet_min.
// beam.triage_batch_min and beam.triage_batch_count are the others.

package dobbyengine

import (
	"math"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
)

// TriageSetting is the triage settings of one place, as the per-task lookup resolves them.
type TriageSetting struct {
	// Cadence is beam.triage_cadence: immediate, batch or off.
	Cadence string
	// Types is the type labels beam.triage_types names, trimmed, with no empty label.
	Types []string
	// QuietMin is beam.triage_quiet_min, the minutes with no fresh covered note filed after which a batch goes; at least 1.
	QuietMin int
	// BatchMin is beam.triage_batch_min, the most minutes a covered note waits before a batch lists it; at least 1.
	// It also bounds a note's wait for the agent that filed it, under immediate as under batch.
	BatchMin int
	// BatchCount is beam.triage_batch_count, the count of fresh covered notes that sends a batch at once; 0 sets none.
	BatchCount int
}

// LookupTriage returns the triage settings of the place at the chain's head.
// Each key is read as the per-task lookup reads it.
// A value a key does not take is refused, naming the place that set it.
func LookupTriage(chain TaskSettingChain) (TriageSetting, error) {
	cadence, err := lookupTaskSetting(chain, beamsetting.TriageCadenceKey)
	if err != nil {
		return TriageSetting{}, err
	}
	types, err := lookupTaskSetting(chain, beamsetting.TriageTypesKey)
	if err != nil {
		return TriageSetting{}, err
	}
	quietMin, err := lookupTriageNumber(chain, beamsetting.TriageQuietMinKey)
	if err != nil {
		return TriageSetting{}, err
	}
	batchMin, err := lookupTriageNumber(chain, beamsetting.TriageBatchMinKey)
	if err != nil {
		return TriageSetting{}, err
	}
	batchCount, err := lookupTriageNumber(chain, beamsetting.TriageBatchCountKey)
	if err != nil {
		return TriageSetting{}, err
	}
	return TriageSetting{Cadence: cadence, Types: splitCommaList(types), QuietMin: quietMin, BatchMin: batchMin, BatchCount: batchCount}, nil
}

// lookupTriageNumber returns the value of a whole-number triage key over chain.
func lookupTriageNumber(chain TaskSettingChain, key string) (int, error) {
	text, err := lookupTaskSetting(chain, key)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(text)
}

// splitCommaList splits a comma-separated text, such as beam.triage_types, into trimmed items and drops the empty ones.
func splitCommaList(text string) []string {
	var types []string
	for _, item := range strings.Split(text, ",") {
		if label := strings.TrimSpace(item); label != "" {
			types = append(types, label)
		}
	}
	return types
}

// triageTakes says what each triage key but the cadence takes, for a refusal.
var triageTakes = map[string]string{
	beamsetting.TriageTypesKey:      "a text naming at least one type label, comma-separated",
	beamsetting.TriageQuietMinKey:   "a whole number of at least 1",
	beamsetting.TriageBatchMinKey:   "a whole number of at least 1",
	beamsetting.TriageBatchCountKey: "a whole number of at least 0",
}

// checkTriageValue returns the text of a triage key's value, and false when the key does not take it.
// key is a key of triageTakes.
func checkTriageValue(key string, value any) (string, bool) {
	if key == beamsetting.TriageTypesKey {
		text, isText := value.(string)
		return text, isText && len(splitCommaList(text)) > 0
	}
	number, whole := wholeNumber(value)
	least := 0
	if key == beamsetting.TriageQuietMinKey || key == beamsetting.TriageBatchMinKey {
		least = 1
	}
	return strconv.Itoa(number), whole && number >= least
}

// wholeNumber returns value as an int when it is a YAML integer,
// or a float64 with no fraction as a board entry's JSON run_settings hold one.
func wholeNumber(value any) (int, bool) {
	switch number := value.(type) {
	case int:
		return number, true
	case float64:
		if number == math.Trunc(number) && math.Abs(number) < math.MaxInt32 {
			return int(number), true
		}
	}
	return 0, false
}
