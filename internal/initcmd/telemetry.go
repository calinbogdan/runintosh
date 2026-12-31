package initcmd

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/calinbogdan/runintosh/internal/config"
	"github.com/calinbogdan/runintosh/internal/prompt"
)

// Telemetry executes `runintosh telemetry` with the arguments after
// "telemetry": it asks only init's questions about metrics, saves the answers,
// then calls apply to act on them.
func Telemetry(args []string, out io.Writer, apply func(path string) error) error {
	return command{ask: prompt.Terminal{}, isTTY: prompt.IsTTY, out: out}.telemetry(args, apply)
}

func (c command) telemetry(args []string, apply func(path string) error) error {
	fs := flag.NewFlagSet("runintosh telemetry", flag.ContinueOnError)
	fs.SetOutput(c.out)
	fs.Usage = func() {
		fmt.Fprintln(c.out, "Choose where this Mac sends metrics, or turn them off. Your runner is left alone.\n\nUsage: runintosh telemetry [flags]\n\nFlags:")
		fs.PrintDefaults()
	}
	path := fs.String("config", "", "config `file` (default ~/.config/runintosh/config.json)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if !c.isTTY() {
		return errors.New("telemetry needs a terminal; to answer with flags instead, use: runintosh init --yes --metrics-endpoint")
	}
	if *path == "" {
		p, err := config.DefaultPath()
		if err != nil {
			return err
		}
		*path = p
	}
	cfg, err := config.Load(*path)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("choose what this Mac is for first: runintosh init")
	}
	if err != nil {
		return err
	}
	if !cfg.RunnerHere() {
		return config.ErrMetricsNeedRunner
	}
	headers, err := config.LoadHeaders(*path)
	if err != nil {
		return err
	}

	// Running this command is a sign of wanting them.
	err = c.askMetrics(&cfg, &headers, serviceOf(cfg.Metrics), true)
	if err == nil && cfg.Metrics != nil {
		fmt.Fprintf(c.out, "\nA login item will send metrics to %s every minute.\n", config.Redacted(cfg.Metrics.Endpoint))
		c.metricsNotice(cfg.Metrics.Endpoint)
		fmt.Fprintln(c.out)
		var ok bool
		if ok, err = c.ask.Confirm("Save and start sending?", "", true); err == nil && !ok {
			return ErrCancelled
		}
	}
	if errors.Is(err, prompt.ErrAborted) {
		return ErrCancelled
	}
	if err != nil {
		return err
	}
	if err := saveChoices(*path, cfg, headers); err != nil {
		return err
	}
	return apply(*path)
}
