package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/calinbogdan/runintosh/internal/initcmd"
	"github.com/calinbogdan/runintosh/internal/setup"
	"github.com/calinbogdan/runintosh/internal/status"
	"github.com/calinbogdan/runintosh/internal/update"
)

// version is set when a release is built.
var version = "dev"

const usage = `runintosh turns a Mac into a GitHub Actions runner, a Sandcastle host, or both.

Usage:
  runintosh init       Choose what this Mac is for, then set it up
  runintosh setup      Set up this Mac from your saved choices
  runintosh workflows  Move workflow jobs to this Mac, through a pull request
  runintosh start      Run jobs in this window, if you chose to start the runner yourself
  runintosh status     Watch this Mac's runners and the jobs they're running
  runintosh telemetry  Choose where this Mac sends metrics, or turn them off
  runintosh reset      Undo setup and delete your saved choices
  runintosh update     Update runintosh to the newest release
  runintosh --version  Show the installed version

Add --help to a command for its flags.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		return
	}
	// Ctrl+C cancels the current step instead of ending the program, so that a
	// command can still log out of GitHub.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	exit := func(err error) {
		if err != nil && ctx.Err() != nil {
			// Whatever failed did so because it was interrupted.
			err = context.Canceled
		}
		exit(err)
	}
	args := os.Args[2:]
	switch os.Args[1] {
	case "init":
		exit(initcmd.Run(args, os.Stdout, func(path string, allowPublic bool) error {
			setupArgs := []string{"--config", path}
			if allowPublic {
				setupArgs = append(setupArgs, "--allow-public-repo")
			}
			return setup.Run(ctx, setupArgs, version, os.Stdout)
		}))
	case "setup":
		exit(setup.Run(ctx, args, version, os.Stdout))
	case "workflows":
		exit(setup.Workflows(ctx, args, os.Stdout))
	case "start":
		exit(setup.Start(ctx, args, os.Stdout))
	case "status":
		exit(status.Run(ctx, args, os.Stdout))
	case "telemetry":
		exit(initcmd.Telemetry(args, os.Stdout, func(path string) error {
			return setup.Telemetry(ctx, path, version, os.Stdout)
		}))
	case "reset":
		exit(setup.Reset(ctx, args, os.Stdout))
	case "report": // for the login item, so not in the usage
		exit(status.Report(ctx, args, version, os.Stdout))
	case "record": // for the login item, so not in the usage
		exit(setup.Record(ctx, args, os.Stdout))
	case "update":
		exit(update.Run(ctx, args, version, os.Stdout))
	case "version", "--version":
		fmt.Println("runintosh", version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "Unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
}

func exit(err error) {
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		os.Exit(0)
	case errors.Is(err, initcmd.ErrCancelled), errors.Is(err, setup.ErrCancelled):
		fmt.Fprintln(os.Stderr, err)
		os.Exit(130)
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(os.Stderr, "Stopped part way. To finish, run the command again.")
		os.Exit(130)
	}
	fmt.Fprintln(os.Stderr, "Error:", err)
	os.Exit(1)
}
