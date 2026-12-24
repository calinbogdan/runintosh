package initcmd

import "github.com/charmbracelet/huh"

type option struct{ label, value string }

// prompter asks the questions, so tests can answer them without a terminal.
type prompter interface {
	multi(title string, opts []option, current []string) ([]string, error)
	choose(title, help string, opts []option, current string) (string, error)
	text(title, help, current string, validate func(string) error) (string, error)
	confirm(title, help string, current bool) (bool, error)
}

type terminal struct{}

func (terminal) multi(title string, opts []option, current []string) ([]string, error) {
	v := append([]string(nil), current...)
	err := run(huh.NewMultiSelect[string]().Title(title).Description("Space to select, Enter to continue").
		Options(huhOptions(opts)...).Value(&v).
		Validate(func(s []string) error {
			if len(s) == 0 {
				return errNoUse
			}
			return nil
		}))
	return v, err
}

func (terminal) choose(title, help string, opts []option, current string) (string, error) {
	v := current
	err := run(huh.NewSelect[string]().Title(title).Description(help).Options(huhOptions(opts)...).Value(&v))
	return v, err
}

func (terminal) text(title, help, current string, validate func(string) error) (string, error) {
	v := current
	err := run(huh.NewInput().Title(title).Description(help).Value(&v).Validate(validate))
	return v, err
}

func (terminal) confirm(title, help string, current bool) (bool, error) {
	v := current
	err := run(huh.NewConfirm().Title(title).Description(help).Value(&v))
	return v, err
}

func run(f huh.Field) error { return huh.NewForm(huh.NewGroup(f)).Run() }

func huhOptions(opts []option) []huh.Option[string] {
	out := make([]huh.Option[string], len(opts))
	for i, o := range opts {
		out[i] = huh.NewOption(o.label, o.value)
	}
	return out
}
