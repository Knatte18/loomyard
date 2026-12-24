// Package haltnote is the sole renderer and parser of the halt note loom writes into its friction directory
// when a run halts `blocked` or `failed`.
// Render produces the note's bytes, Parse reads them back tolerantly,
// and IsNoteName tells a halt note from any other file in the directory.
// It imports the standard library only, so that a note can be parsed without further dependencies.
package haltnote
