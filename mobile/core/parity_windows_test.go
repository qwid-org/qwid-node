package core_test

import "testing"

// The files of this package marked !windows compare the core with the node's
// own packages, and those do not build on Windows (RocksDB, and Unix file
// ownership in package wallet). What the comparison pins, the vectors, is
// replayed there by the self-test.
func TestParityWithNode(t *testing.T) {
	t.Skip("the node's packages do not build on Windows: the comparison runs on Linux and macOS")
}
