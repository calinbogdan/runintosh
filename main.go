package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/calinbogdan/runintosh/internal/initcmd"
)

// version is set when a release is built.
var version = "dev"

const usage = `runintosh turns a Mac into a GitHub Actions runner, a Sandcastle host, or both.

Usage:
  runintosh init       Choose what this Mac is for
  runintosh --version  Show the installed version

Run "runintosh init --help" for its flags.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		return
	}
	switch os.Args[1] {
	case "init":
		err := initcmd.Run(os.Args[2:], os.Stdout)
		switch {
		case err == nil, errors.Is(err, flag.ErrHelp):
		case errors.Is(err, initcmd.ErrCancelled):
			fmt.Fprintln(os.Stderr, err)
			os.Exit(130)
		default:
			fmt.Fprintln(os.Stderr, "Error:", err)
			os.Exit(1)
		}
	case "version", "--version":
		fmt.Println("runintosh", version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "Unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
}
