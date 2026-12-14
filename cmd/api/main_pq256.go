//go:build qwid256

package main

import (
	"fmt"
	"os"
)

// The API and the phone wallet it serves read and write 20-byte QWID
// addresses (its address parsing, index and node calls), so it does not run
// in the qwid256 profile, as the sale integration does not.
func main() {
	fmt.Fprintln(os.Stderr, "api: the QWID API serves 20-byte addresses and does not run in the qwid256 profile")
	os.Exit(1)
}
