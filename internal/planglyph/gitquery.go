// gitquery.go holds the classification both git-running quarry queries share:
// which error, if any, a query that ran git reports.

package planglyph

import "fmt"

// gitQueryFacts is what a caller read after a quarry query that ran git.
type gitQueryFacts struct {
	// GitFailure is the captured failure of a git call that failed other than by git rejecting it.
	GitFailure error
	// QuarryErr is the error quarry's method returned.
	QuarryErr error
	// Op is the operation as the error messages spell it.
	Op string
	// CountedAs is the word of the length message when the answer must hold one result per target.
	// It is empty when the answer's length is not checked.
	CountedAs string
	// Results is the answer's length.
	Results int
	// Targets is the target count.
	Targets int
}

// gitQueryError returns the error a query that ran git reports, or nil when its answer is usable.
// A captured git failure outranks quarry's answer, even a successful one, and stays outside ErrQuarryUnavailable.
// A quarry error, or else an answer of the wrong length, is wrapped in ErrQuarryUnavailable.
func gitQueryError(f gitQueryFacts) error {
	if f.GitFailure != nil {
		return fmt.Errorf("planglyph: %s: %w", f.Op, f.GitFailure)
	}
	if f.QuarryErr != nil {
		return fmt.Errorf("%w: %s: %v", ErrQuarryUnavailable, f.Op, f.QuarryErr)
	}
	if f.CountedAs != "" && f.Results != f.Targets {
		return fmt.Errorf("%w: %s returned %d result(s) for %d target(s)", ErrQuarryUnavailable, f.CountedAs, f.Results, f.Targets)
	}
	return nil
}
