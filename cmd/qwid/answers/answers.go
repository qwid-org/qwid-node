// Package answers keeps stdout for what a command answers, which scripts read.
// Package common and the log write to os.Stdout while the program's packages are
// initialised, before main runs. Go initialises packages in the order of their
// import paths once what they import is ready, so this one, which imports only
// os, comes before them and points os.Stdout at stderr; main puts Stdout back.
package answers

import "os"

// Stdout is the program's real standard output.
var Stdout = os.Stdout

func init() { os.Stdout = os.Stderr }
