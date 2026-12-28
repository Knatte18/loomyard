// gitquery.go decides which error, if any, a quarry query that ran git reports.

package planglyph

import "fmt"

// gitQueryFacts is the outcome of one quarry query that ran git.
type gitQueryFacts struct {
	// GitFailure is the captured failure of a git call that failed other than by git rejecting it.
	GitFailure error
	// QuarryErr is the error quarry's method returned.
	QuarryErr error
	// Op is the operation as the error messages spell it.
	Op string
}

// gitQueryError returns the error a query that ran git reports, or nil when its answer is usable.
// A captured git failure outranks quarry's answer, even a successful one, and stays outside ErrQuarryUnavailable.
// A quarry error is wrapped in ErrQuarryUnavailable.
func gitQueryError(f gitQueryFacts) error {
	if f.GitFailure != nil {
		return fmt.Errorf("planglyph: %s: %w", f.Op, f.GitFailure)
	}
	if f.QuarryErr != nil {
		return fmt.Errorf("%w: %s: %v", ErrQuarryUnavailable, f.Op, f.QuarryErr)
	}
	return nil
}
