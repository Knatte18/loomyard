// burler_test.go holds the minimal profile the Burler row producers' tests share.

package shedadapters

import (
	"github.com/Knatte18/loomyard/internal/burlerengine"
)

// simpleBurlerProfile returns a minimal burlerengine.Profile for the row producers' tests.
// Its content fields are irrelevant, since the row producers never invoke burlerengine's own validation.
func simpleBurlerProfile() burlerengine.Profile {
	return burlerengine.Profile{
		Rubric:   "rubric text",
		FixScope: burlerengine.FixScopeOverlay,
	}
}
