// Command bita is the Bitácora CLI: a context versioning tool for coding agents.
package main

import (
	"os"

	"github.com/mothylag/bitacora-cli/internal/cli"
)

func main() {
	if err := cli.Execute(); err != nil {
		os.Exit(1)
	}
}
