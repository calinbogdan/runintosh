// Package update implements `runintosh update`: it replaces the running program
// with the newest release, as running install.sh again would.
package update

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/calinbogdan/runintosh/internal/download"
)

const repoURL = "https://github.com/calinbogdan/runintosh"

type command struct {
	ctx     context.Context
	version string // of the running program
	program string // its path, with links resolved
	repoURL string
	out     io.Writer
}

// Run executes `runintosh update` with the arguments after "update".
func Run(ctx context.Context, args []string, version string, out io.Writer) error {
	program, err := os.Executable()
	if err != nil {
		return err
	}
	if program, err = filepath.EvalSymlinks(program); err != nil {
		return err
	}
	return command{ctx: ctx, version: version, program: program, repoURL: repoURL, out: out}.run(args)
}

func (c command) run(args []string) error {
	fs := flag.NewFlagSet("runintosh update", flag.ContinueOnError)
	fs.SetOutput(c.out)
	fs.Usage = func() {
		fmt.Fprintln(c.out, "Update runintosh to the newest release. Your saved choices and your runner are kept.\n\nUsage: runintosh update")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if strings.Contains(c.program, "/Cellar/") || strings.Contains(c.program, "/Caskroom/") {
		return errors.New("Homebrew installed this copy, so update it with: brew upgrade runintosh")
	}
	if !semver.IsValid(c.version) {
		return fmt.Errorf("this copy (%s) isn't a release, so update can't tell what is newer. To get the newest release, use the install command at %s", c.version, c.repoURL)
	}
	newest, err := c.newest()
	if err != nil {
		return fmt.Errorf("looking for the newest release: %w", err)
	}
	if semver.Compare(newest, c.version) <= 0 {
		fmt.Fprintf(c.out, "runintosh %s is up to date.\n", c.version)
		return nil
	}
	fmt.Fprintf(c.out, "Downloading runintosh %s...\n", newest)
	if err := c.install(newest); err != nil {
		return fmt.Errorf("updating to %s: %w\nYou still have %s", newest, err, c.version)
	}
	fmt.Fprintf(c.out, "Updated runintosh from %s to %s.\n", c.version, newest)
	return nil
}

var feedTag = regexp.MustCompile(`/releases/tag/(v[0-9A-Za-z.+-]*)"`)

// newest finds the release install.sh would pick. GitHub's "latest" skips
// pre-releases, so until there is a stable release this uses the feed.
func (c command) newest() (string, error) {
	_, final, err := c.get(c.repoURL + "/releases/latest")
	if err == nil && strings.Contains(final, "/releases/tag/") && semver.IsValid(path.Base(final)) {
		return path.Base(final), nil
	}
	feed, _, err := c.get(c.repoURL + "/releases.atom")
	if err != nil {
		return "", err
	}
	m := feedTag.FindStringSubmatch(feed)
	if m == nil || !semver.IsValid(m[1]) {
		return "", errors.New("there are no releases")
	}
	return m[1], nil
}

func (c command) install(tag string) error {
	base := c.repoURL + "/releases/download/" + tag + "/"
	archive := "runintosh_darwin_" + runtime.GOARCH + ".tar.gz"
	sums, _, err := c.get(base + "checksums.txt")
	if err != nil {
		return err
	}
	sum := ""
	for _, line := range strings.Split(sums, "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[1] == archive {
			sum = f[0]
		}
	}
	if sum == "" {
		return errors.New("the release has no checksum for this Mac's download")
	}
	// Next to the program, so that replacing it is a single rename.
	tmp, err := os.MkdirTemp(filepath.Dir(c.program), ".runintosh-update-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	file := filepath.Join(tmp, archive)
	if err := download.File(c.ctx, base+archive, sum, file); err != nil {
		return err
	}
	if out, err := exec.CommandContext(c.ctx, "/usr/bin/tar", "-xzf", file, "-C", tmp, "runintosh").CombinedOutput(); err != nil {
		return fmt.Errorf("unpacking: %w: %s", err, out)
	}
	fresh := filepath.Join(tmp, "runintosh")
	got, err := exec.CommandContext(c.ctx, fresh, "--version").Output()
	if err != nil {
		return fmt.Errorf("the new version doesn't run on this Mac: %w", err)
	}
	if strings.TrimSpace(string(got)) != "runintosh "+tag {
		return fmt.Errorf("the download is %s", strings.TrimSpace(string(got)))
	}
	return os.Rename(fresh, c.program)
}

// get returns a small text file and the address it ended up at.
func (c command) get(url string) (body, final string, err error) {
	ctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("%s answered %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return string(data), resp.Request.URL.String(), err
}
