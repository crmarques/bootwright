package v1alpha1

// codedError names the diagnostic of a graph refusal. The graph report reads
// the code from the error chain, never from its text.
type codedError struct {
	code string
	err  error
}

func (e *codedError) Error() string { return e.err.Error() }
func (e *codedError) Unwrap() error { return e.err }
