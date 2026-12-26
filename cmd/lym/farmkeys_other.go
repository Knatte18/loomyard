//go:build !linux

// farmkeys_other.go takes no keys on a system that runs no farm window.

package main

import "os"

// readKeysSingly reports that terminal hands over no single keys here.
func readKeysSingly(*os.File) (func(), bool) { return nil, false }
