// The program bootwright builds a platform from declared input. See internal/cli.
package main

import (
	"os"

	"github.com/crmarques/bootwright/internal/cli"
)

func main() { os.Exit(cli.Main(os.Args[1:])) }
