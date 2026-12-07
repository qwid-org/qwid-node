package blocks

import "errors"

// ErrNothingApplied marks a failure of block application that came before
// its first state change (AUD5-3A-4, design section 2, X-4): the header
// signature and the state root are checked on the parent's state and
// change nothing. A reset to the parent that is refused after such a
// failure leaves the node on intact state; one refused after any other
// failure leaves it on half-applied state.
var ErrNothingApplied = errors.New("refused before any state change")

// StateChanged reports whether the failed application err reports may have
// changed the state: false for nil and for an error wrapping
// ErrNothingApplied, true for everything else (conservative - an error that
// does not say otherwise counts as state-changing).
func StateChanged(err error) bool {
	return err != nil && !errors.Is(err, ErrNothingApplied)
}

// nothingAppliedError is err marked as ErrNothingApplied, its message kept.
type nothingAppliedError struct{ err error }

func (e nothingAppliedError) Error() string   { return e.err.Error() }
func (e nothingAppliedError) Unwrap() []error { return []error{e.err, ErrNothingApplied} }

// markNothingApplied wraps err (non-nil) as a failure before any state change.
func markNothingApplied(err error) error {
	if errors.Is(err, ErrNothingApplied) {
		return err
	}
	return nothingAppliedError{err: err}
}
