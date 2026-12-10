// Command vuldeploy deploys Vulhub environments into isolated Docker ranges
// and runs the multi-user web platform.
package main

import (
	"os"

	"github.com/dover247/vuldeploy/internal/cli"
)

// version is set with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	cli.Version = version
	os.Exit(cli.Main(os.Args[1:]))
}
