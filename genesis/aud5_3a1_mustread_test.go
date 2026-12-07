package genesis

import "fmt"

// mustRead unwraps a key-registry reader's answer (AUD5-3A-1: the readers
// answer with an error too); a test that expects an answer fails on an error.
func mustRead[T any](v T, err error) T {
	if err != nil {
		panic(fmt.Sprintf("key registry read failed in a test: %v", err))
	}
	return v
}
