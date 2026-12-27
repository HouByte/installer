package main

import (
	"os"

	"github.com/HouByte/installer/internal/cli"
	"github.com/HouByte/installer/internal/platform"
)

func main() {
	platform.IgnoreBrokenPipe()
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
