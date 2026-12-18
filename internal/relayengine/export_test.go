// export_test.go exposes the forward file's unexported pieces to the package's external tests.

package relayengine

var (
	// WriteForward exposes writeForward.
	WriteForward = writeForward
	// InstructionOf exposes instructionOf.
	InstructionOf = instructionOf
	// VerdictOf exposes verdictOf.
	VerdictOf = verdictOf
)

// Instruction exposes the instruction type.
type Instruction = instruction
