//go:build !windows

package ui

import "os"

func initTerminal() (isTTY bool, supportsColor bool) {
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false, false
	}
	isTTY = (fi.Mode() & os.ModeCharDevice) != 0
	if !isTTY {
		return false, false
	}
	if os.Getenv("TERM") == "dumb" {
		return true, false
	}
	return true, true
}
