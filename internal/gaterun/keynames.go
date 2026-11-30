// keynames.go declares the gate.yaml key paths the guards' lines cite and renders a key's full name.
// It also writes one such line to a writer.

package gaterun

import (
	"io"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

// ConfigModule is the config module whose file is gate.yaml.
const ConfigModule = "gate"

// BusyQuitSecKey is the gate.yaml key of the CPU watchdog's busy window.
const BusyQuitSecKey = "busy_quit_sec"

// MemoryQuitMBKey is the gate.yaml key of the memory guard's limit.
const MemoryQuitMBKey = "memory_quit_mb"

// TiersKey is the gate.yaml key that holds the tiers.
const TiersKey = "tiers"

// TierMemoryMBLeaf is the key of a tier's memory limit inside its mapping.
const TierMemoryMBLeaf = "memory_mb"

// keyName returns the full name of the gate.yaml key at path.
func keyName(path string) string {
	return configengine.KeyName(ConfigModule, path)
}

// tierKeyName returns the full name of the key leaf of the gate.yaml tier named tier.
func tierKeyName(tier, leaf string) string {
	return keyName(TiersKey + "." + tier + "." + leaf)
}

// printLine writes line and a newline to w, doing nothing for a nil w.
func printLine(w io.Writer, line string) {
	if w == nil {
		return
	}
	if _, err := io.WriteString(w, line+"\n"); err != nil {
		logger.Warn("gate test: could not write a line to stderr", "cause", err)
	}
}
