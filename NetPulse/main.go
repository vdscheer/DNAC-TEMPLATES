package main

import (
	"os"

	"netpulse/cmd"
)

func main() {
	os.Exit(cmd.Execute(os.Args[1:]))
}
