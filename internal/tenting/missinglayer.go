// missinglayer.go reads tenter's refusal of a start that lacks a layer its approval had.
// It starts tenter again where the cause is a binary replaced on disk while the start ran.

package tenting

import (
	"os"
	"regexp"

	"github.com/Knatte18/loomyard/internal/logger"
)

// missingLayerLine matches the line tenter refuses a start with when a layer enforced at the approval is missing.
var missingLayerLine = regexp.MustCompile(`tenter: ([a-z]+) was enforced when config .* was approved and is missing now`)

// replacedBinaryStarts is how many starts StartThroughReplacement makes at most.
const replacedBinaryStarts = 3

// MissingLayer answers the layer whose absence output, a refused start's standard error, names as the refusal's cause.
// The start's config directory is then approved, and the approval had the layer.
// It answers "" for every other output.
func MissingLayer(output string) string {
	match := missingLayerLine.FindStringSubmatch(output)
	if match == nil {
		return ""
	}
	return match[1]
}

// StartThroughReplacement runs start, which starts tenter through the binary at program, and answers its error.
// tenter tries its layers in a child that mounts tenter's own binary by its file name.
// A binary replaced on disk since tenter started has no file of that name left to mount.
// tenter then reports a layer missing that the machine enforces.
// A start refused for a missing layer is therefore made again when the file at program was replaced meanwhile.
// The new start runs the new binary, which tries every layer and reads the approval afresh.
// start's error must hold tenter's output, and a refused start must have left nothing to undo.
func StartThroughReplacement(program string, start func() error) error {
	for try := 1; ; try++ {
		before, statErr := os.Stat(program)
		err := start()
		if err == nil || statErr != nil || try == replacedBinaryStarts {
			return err
		}
		layer := MissingLayer(err.Error())
		if layer == "" {
			return err
		}
		after, statErr := os.Stat(program)
		if statErr != nil || os.SameFile(before, after) {
			return err
		}
		logger.Info("tenting: the binary was replaced while tenter started, so the start is made again", "exe", program, "layer", layer, "attempt", try)
	}
}
