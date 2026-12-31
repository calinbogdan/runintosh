// Package prompt asks the user questions in the terminal.
package prompt

import (
	"errors"
	"os"

	"github.com/charmbracelet/huh"
	"golang.org/x/term"
)

// ErrAborted means the user pressed Ctrl+C at a question.
var ErrAborted = huh.ErrUserAborted

type Option struct{ Label, Value string }

// Prompter asks the questions, so tests can answer them without a terminal.
type Prompter interface {
	Multi(title string, opts []Option, current []string) ([]string, error)
	Choose(title, help string, opts []Option, current string) (string, error)
	Text(title, help, current string, validate func(string) error) (string, error)
	// Secret is Text that hides what is typed.
	Secret(title, help, current string, validate func(string) error) (string, error)
	Confirm(title, help string, current bool) (bool, error)
}

// Terminal is the Prompter for real use.
type Terminal struct{}

// IsTTY reports whether questions can be asked.
func IsTTY() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// longList is the number of options above which a list scrolls.
const longList = 12

func (Terminal) Multi(title string, opts []Option, current []string) ([]string, error) {
	v := append([]string(nil), current...)
	f := huh.NewMultiSelect[string]().Title(title).Description("Space to select, Enter to continue").
		Options(huhOptions(opts)...).Value(&v).
		Validate(func(s []string) error {
			if len(s) == 0 {
				return errors.New("choose at least one")
			}
			return nil
		})
	if len(opts) > longList {
		f = f.Height(longList + 3)
	}
	err := run(f)
	return v, err
}

func (Terminal) Choose(title, help string, opts []Option, current string) (string, error) {
	v := current
	f := huh.NewSelect[string]().Title(title).Description(help).Options(huhOptions(opts)...).Value(&v)
	if len(opts) > longList {
		f = f.Height(longList + 3)
	}
	err := run(f)
	return v, err
}

func (Terminal) Text(title, help, current string, validate func(string) error) (string, error) {
	v := current
	err := run(huh.NewInput().Title(title).Description(help).Value(&v).Validate(validate))
	return v, err
}

func (Terminal) Secret(title, help, current string, validate func(string) error) (string, error) {
	v := current
	err := run(huh.NewInput().Title(title).Description(help).EchoMode(huh.EchoModePassword).Value(&v).Validate(validate))
	return v, err
}

func (Terminal) Confirm(title, help string, current bool) (bool, error) {
	v := current
	err := run(huh.NewConfirm().Title(title).Description(help).Value(&v))
	return v, err
}

func run(f huh.Field) error { return huh.NewForm(huh.NewGroup(f)).Run() }

func huhOptions(opts []Option) []huh.Option[string] {
	out := make([]huh.Option[string], len(opts))
	for i, o := range opts {
		out[i] = huh.NewOption(o.Label, o.Value)
	}
	return out
}
