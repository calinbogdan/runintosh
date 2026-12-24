// Package github talks to GitHub through its own command line tool, gh, so
// runintosh never sees a password or stores a token.
package github

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// ScopeWorkflow is needed to change workflow files. Every gh login has the
	// repo scope, which covers the rest.
	ScopeWorkflow = "workflow"

	deviceURL = "https://github.com/login/device"
)

// Error is a refusal from GitHub.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("GitHub answered %d: %s", e.Status, e.Message)
}

// IsStatus reports whether err is GitHub answering with the given status.
func IsStatus(err error, status int) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == status
}

// Client runs gh.
type Client struct {
	ctx context.Context
	// find returns the gh to use, installing it first if allowed.
	find func(install bool) (string, error)
	out  io.Writer
	open func(url string) error

	bin string
	// loggedInAs is set only if this client did the logging in.
	loggedInAs string
}

// New returns a client that uses the gh on PATH, or else its own copy in dir.
func New(ctx context.Context, dir string, out io.Writer) *Client {
	return &Client{
		ctx: ctx, out: out,
		find: func(install bool) (string, error) { return find(ctx, dir, install, out) },
		open: func(url string) error { return exec.Command("open", url).Run() },
	}
}

// User is the logged-in account, or "" if there is none.
func (c *Client) User() (string, error) {
	user, _, err := c.user()
	return user, err
}

func (c *Client) user() (name string, header http.Header, err error) {
	if c.bin == "" {
		if c.bin, err = c.find(false); err != nil || c.bin == "" {
			return "", nil, err
		}
	}
	out, err := c.gh(nil, "api", "-i", "user")
	if err != nil {
		var exit *exec.ExitError
		// gh exits with 4 when nobody is logged in; 401 means the login expired.
		if IsStatus(err, http.StatusUnauthorized) || errors.As(err, &exit) && exit.ExitCode() == 4 {
			return "", nil, nil
		}
		return "", nil, err
	}
	// gh prints HTTP/2 status lines, which http.ReadResponse can't parse.
	head, body, ok := strings.Cut(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n\n")
	var u struct{ Login string }
	if !ok || json.Unmarshal([]byte(body), &u) != nil || u.Login == "" {
		return "", nil, errors.New("couldn't tell which GitHub account is logged in")
	}
	header = http.Header{}
	for _, line := range strings.Split(head, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			header.Add(k, strings.TrimSpace(v))
		}
	}
	return u.Login, header, nil
}

// LogIn makes sure someone is logged in with the extra scopes, asking them to
// approve in the browser if not.
func (c *Client) LogIn(scopes ...string) error {
	user, header, err := c.user()
	if err != nil {
		return err
	}
	if user == "" {
		if c.bin == "" {
			if c.bin, err = c.find(true); err != nil {
				return err
			}
		}
		args := []string{"auth", "login", "--hostname", "github.com", "--web", "--git-protocol", "https", "--skip-ssh-key"}
		if err := c.approve(append(args, scopeArgs(scopes)...)); err != nil {
			return fmt.Errorf("logging in to GitHub: %w", err)
		}
		if user, header, err = c.user(); err != nil {
			return err
		}
		if user == "" {
			return errors.New("GitHub login didn't complete")
		}
		c.loggedInAs = user
	}
	// Tokens from outside gh, such as GH_TOKEN, may not list any scopes.
	if held, listed := header["X-Oauth-Scopes"]; listed {
		var missing []string
		for _, s := range scopes {
			if !slices.Contains(strings.Split(strings.Join(held, ", "), ", "), s) {
				missing = append(missing, s)
			}
		}
		if len(missing) > 0 {
			fmt.Fprintf(c.out, "GitHub needs your approval for one more permission: %s.\n", strings.Join(missing, ", "))
			if err := c.approve(append([]string{"auth", "refresh", "--hostname", "github.com"}, scopeArgs(missing)...)); err != nil {
				return fmt.Errorf("adding a GitHub permission: %w", err)
			}
		}
	}
	return nil
}

func scopeArgs(scopes []string) []string {
	if len(scopes) == 0 {
		return nil
	}
	return []string{"--scopes", strings.Join(scopes, ",")}
}

// approve runs a gh login step, which shows a one-time code and waits.
//
// gh's own prompts are off because they also offer to change Git's settings.
// That stops it opening the browser, so this does.
func (c *Client) approve(args []string) error {
	fmt.Fprintf(c.out, "\nOpening %s in your browser. Enter this one-time code there:\n", deviceURL)
	cmd := c.command(args...)
	cmd.Stdout, cmd.Stderr = c.out, c.out
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = c.open(deviceURL) // gh prints the address too
	return cmd.Wait()
}

// Close logs out if this client logged in. Jobs run as the same macOS user, so
// a login left behind would be open to them.
func (c *Client) Close() {
	if c.loggedInAs == "" {
		return
	}
	// Still log out after Ctrl+C.
	c.ctx = context.WithoutCancel(c.ctx)
	if _, err := c.gh(nil, "auth", "logout", "--hostname", "github.com", "--user", c.loggedInAs); err != nil {
		fmt.Fprintf(c.out, "Warning: couldn't log out of GitHub (%v). Jobs on this Mac could use your login. Run: %s auth logout\n", err, c.bin)
		return
	}
	c.loggedInAs = ""
	fmt.Fprintln(c.out, "Logged out of GitHub, so jobs on this Mac can't use your login.")
}

// KeptLogin reports whether a login that was here before will stay.
func (c *Client) KeptLogin() bool { return c.loggedInAs == "" }

// API calls GitHub's REST API. body is sent as JSON unless nil, and the answer
// is decoded into into unless nil.
func (c *Client) API(method, path string, body, into any) error {
	if c.bin == "" {
		return errors.New("not logged in to GitHub")
	}
	args := []string{"api", "--method", method, path}
	var in io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		in = bytes.NewReader(data)
		args = append(args, "--input", "-")
	}
	out, err := c.gh(in, args...)
	if err != nil || into == nil {
		return err
	}
	if err := json.Unmarshal(out, into); err != nil {
		return fmt.Errorf("unexpected answer from GitHub for %s: %w", path, err)
	}
	return nil
}

var httpStatus = regexp.MustCompile(`\(HTTP (\d+)\)`)

func (c *Client) gh(in io.Reader, args ...string) ([]byte, error) {
	cmd := c.command(args...)
	var out, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, &out, &stderr
	err := cmd.Run()
	if err == nil {
		return out.Bytes(), nil
	}
	if c.ctx.Err() != nil {
		return nil, c.ctx.Err()
	}
	message := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(stderr.String()), "gh: "))
	if m := httpStatus.FindStringSubmatch(message); m != nil {
		status, _ := strconv.Atoi(m[1])
		return nil, &Error{Status: status, Message: message}
	}
	return nil, fmt.Errorf("gh %s: %w: %s", args[0], err, message)
}

func (c *Client) command(args ...string) *exec.Cmd {
	cmd := exec.CommandContext(c.ctx, c.bin, args...)
	cmd.Env = append(os.Environ(), "GH_HOST=github.com", "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1")
	// Ask gh to stop before killing it: it may be saving a login.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// API is the part of Client that the functions below need.
type API interface {
	API(method, path string, body, into any) error
}

// Repo is a repository as GitHub describes it.
type Repo struct {
	FullName      string `json:"full_name"`
	Private       bool   `json:"private"`
	Archived      bool   `json:"archived"`
	DefaultBranch string `json:"default_branch"`
	Permissions   struct {
		Admin bool `json:"admin"`
	} `json:"permissions"`
}

// GetRepo looks up one repository.
func GetRepo(api API, name string) (Repo, error) {
	var r Repo
	err := api.API("GET", "repos/"+name, nil, &r)
	if IsStatus(err, http.StatusNotFound) {
		return r, fmt.Errorf("%s doesn't exist, or your GitHub account can't see it: %w", name, err)
	}
	return r, err
}

// RunnerRepos lists the private repositories the user can add a runner to,
// most recently used first.
func RunnerRepos(api API) ([]string, error) {
	var names []string
	for page := 1; ; page++ {
		var repos []Repo
		if err := api.API("GET", fmt.Sprintf("user/repos?sort=pushed&per_page=100&page=%d", page), nil, &repos); err != nil {
			return nil, err
		}
		for _, r := range repos {
			if r.Private && r.Permissions.Admin && !r.Archived {
				names = append(names, r.FullName)
			}
		}
		if len(repos) < 100 {
			return names, nil
		}
	}
}

// Runner is a self-hosted runner as GitHub describes it.
type Runner struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Busy   bool   `json:"busy"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

// LabelNames are what a job's runs-on must list to reach this runner.
func (r Runner) LabelNames() []string {
	var out []string
	for _, l := range r.Labels {
		out = append(out, l.Name)
	}
	return out
}

// Runners lists the repository's runners.
func Runners(api API, repo string) ([]Runner, error) {
	var all []Runner
	for page := 1; ; page++ {
		var got struct{ Runners []Runner }
		if err := api.API("GET", fmt.Sprintf("repos/%s/actions/runners?per_page=100&page=%d", repo, page), nil, &got); err != nil {
			return nil, err
		}
		all = append(all, got.Runners...)
		if len(got.Runners) < 100 {
			return all, nil
		}
	}
}

// ReadFile returns a file from a repository. An empty ref means the default branch.
func ReadFile(api API, repo, path, ref string) (string, error) {
	url := "repos/" + repo + "/contents/" + path
	if ref != "" {
		url += "?ref=" + ref
	}
	var f struct{ Type, Encoding, Content string }
	if err := api.API("GET", url, nil, &f); err != nil {
		return "", err
	}
	if f.Type != "file" || f.Encoding != "base64" {
		return "", fmt.Errorf("%s in %s isn't a readable file", path, repo)
	}
	data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
	return string(data), err
}
