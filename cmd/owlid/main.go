// Command owlid is the single Owlid binary: hook adapter, daemon, hub and CLI.
package main

import (
	"os"

	"github.com/EfraHdz-git/owlid/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
