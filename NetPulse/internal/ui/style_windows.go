//go:build windows

package ui

import (
	"os"
	"syscall"
	"unsafe"
)

const enableVirtualTerminalProcessing = 0x0004

func initTerminal() (isTTY bool, supportsColor bool) {
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false, false
	}
	isTTY = (fi.Mode() & os.ModeCharDevice) != 0
	if !isTTY {
		return false, false
	}

	// Enable ANSI Virtual Terminal Processing on Windows PowerShell / cmd.exe
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	getMode := kernel32.NewProc("GetConsoleMode")
	setMode := kernel32.NewProc("SetConsoleMode")

	handle := syscall.Handle(os.Stdout.Fd())
	var mode uint32
	r1, _, _ := getMode.Call(uintptr(handle), uintptr(unsafe.Pointer(&mode)))
	if r1 == 0 {
		// Windows Terminal / ConPTY / Git Bash may still support ANSI
		return true, os.Getenv("WT_SESSION") != "" || os.Getenv("TERM") != ""
	}
	mode |= enableVirtualTerminalProcessing
	r2, _, _ := setMode.Call(uintptr(handle), uintptr(mode))
	return true, r2 != 0
}
