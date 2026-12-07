// Command gpx-stats computes statistics about a GPX file, either from the CLI
// (given a path) or via an embedded web UI (the `serve` subcommand). It embeds
// all resources it needs and never persists data. The one subcommand that opens
// external connections is `elevation`, which sends a track's coordinates to a
// DEM server to fill missing elevations; `serve` and the statistics never do.
package main

import (
	"os"

	"github.com/sgaunet/gpx-stats/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
