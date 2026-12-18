package upgradeauth

import (
	"fmt"
)

// failureRecorder captures testify failure output instead of writing it to
// the real test log, so a unit test can assert on what would have been
// rendered without leaking anything itself.
type failureRecorder struct {
	failures []string
}

func (r *failureRecorder) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

func (r *failureRecorder) FailNow() {}
