// keynames.go renders the full names of the board.yaml lists the package's refusals cite.

package boardengine

import "github.com/Knatte18/loomyard/internal/configengine"

// typesName returns the full name of the board.yaml list of type labels.
func typesName() string {
	return configengine.KeyName("board", "types")
}

// labelsName returns the full name of the board.yaml list of other labels.
func labelsName() string {
	return configengine.KeyName("board", "labels")
}

// intakeTrustedLoginsName returns the full name of the board.yaml list of logins intake trusts.
func intakeTrustedLoginsName() string {
	return configengine.KeyName("board", IntakeTrustedLoginsKey)
}
