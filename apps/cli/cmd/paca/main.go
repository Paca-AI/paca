// Command paca is the Paca command line.
package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/Paca-AI/paca/apps/cli/internal/cli"
)

// version is set by the release build.
var version = "dev"

func main() {
	args := os.Args[1:]
	// Installations of the ACP bridge run it by its own name.
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "paca-acp-bridge" {
		args = cli.LegacyBridgeArgs(args)
	}
	os.Exit(cli.Main(args, version))
}
