// missinglayer.go reads tenter's refusal of a start that lacks a layer its approval had.

package tenting

import "regexp"

// missingLayerLine matches the line tenter refuses a start with when a layer enforced at the approval is missing.
var missingLayerLine = regexp.MustCompile(`tenter: ([a-z]+) was enforced when config .* was approved and is missing now`)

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
