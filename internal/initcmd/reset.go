package initcmd

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/charmbracelet/huh"

	"github.com/calinbogdan/runintosh/internal/config"
)

// Reset executes `runintosh reset` with the arguments after "reset".
func Reset(args []string, out io.Writer) error {
	return command{ask: terminal{}, isTTY: stdioIsTerminal, out: out}.reset(args)
}

// reset deletes the choices init saved. Once a command can set up the Mac,
// reset must undo that first: the choices record what there is to undo.
func (c command) reset(args []string) error {
	fs := flag.NewFlagSet("runintosh reset", flag.ContinueOnError)
	fs.SetOutput(c.out)
	fs.Usage = func() {
		fmt.Fprintln(c.out, "Delete your saved choices, so init starts from scratch. Keeps runintosh installed.\n\nUsage: runintosh reset [flags]\n\nFlags:")
		fs.PrintDefaults()
	}
	path := fs.String("config", "", "config `file` (default ~/.config/runintosh/config.json)")
	yes := fs.Bool("yes", false, "delete without asking")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *path == "" {
		p, err := config.DefaultPath()
		if err != nil {
			return err
		}
		*path = p
	}

	// The file is not parsed, so reset also recovers from a damaged one.
	info, err := os.Lstat(*path)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(c.out, "Nothing to reset: there are no saved choices.")
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a folder, not a config file", *path)
	}
	if !*yes {
		if !c.isTTY() {
			return errors.New("reset needs a terminal to confirm; pass --yes instead")
		}
		ok, err := c.ask.confirm("Delete your saved choices?", *path, false)
		if errors.Is(err, huh.ErrUserAborted) || (err == nil && !ok) {
			return ErrNotReset
		}
		if err != nil {
			return err
		}
	}
	if err := os.Remove(*path); err != nil {
		return err
	}
	// Tidy up our own folder. This fails harmlessly if anything else is in it.
	if dir := filepath.Dir(*path); filepath.Base(dir) == "runintosh" {
		_ = os.Remove(dir)
	}
	fmt.Fprintln(c.out, "Deleted your saved choices. To start again, run: runintosh init")
	return nil
}
