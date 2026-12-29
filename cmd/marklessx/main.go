// Command marklessx finds and removes hidden metadata, AI provenance marks and
// invisible text.
package main

import (
	"os"

	"github.com/savagine/marklessx/internal/cli"
)

func main() { os.Exit(cli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }
