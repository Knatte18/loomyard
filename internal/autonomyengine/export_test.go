// export_test.go exposes the forward file's unexported pieces to the package's external tests.

package autonomyengine

var (
	// WriteForward exposes writeForward.
	WriteForward = writeForward
	// InstructionOf exposes instructionOf.
	InstructionOf = instructionOf
	// VerdictOf exposes verdictOf.
	VerdictOf = verdictOf
	// OfferQuietWindow exposes offerQuietWindow.
	OfferQuietWindow = offerQuietWindow
	// OfferWaitCap exposes offerWaitCap.
	OfferWaitCap = offerWaitCap
)

// Instruction exposes the instruction type.
type Instruction = instruction
