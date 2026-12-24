package setup

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/calinbogdan/runintosh/internal/github"
	"github.com/calinbogdan/runintosh/internal/prompt"
	"github.com/calinbogdan/runintosh/internal/runner"
	"github.com/calinbogdan/runintosh/internal/workflow"
)

const workflowDir = ".github/workflows"

// Workflows executes `runintosh workflows` with the arguments after it.
func Workflows(ctx context.Context, args []string, out io.Writer) error {
	c, err := newCommand(ctx, out)
	if err != nil {
		return err
	}
	return c.workflows(args)
}

func (c command) workflows(args []string) error {
	fs := flag.NewFlagSet("runintosh workflows", flag.ContinueOnError)
	fs.SetOutput(c.out)
	fs.Usage = func() {
		c.printf("Choose workflow jobs to move to this Mac. Opens a pull request; never changes a branch directly.\n\nUsage: runintosh workflows [flags]\n\nFlags:")
		fs.PrintDefaults()
	}
	allowPublic := fs.Bool("allow-public-repo", false, "allow a public repository, whose pull requests may run code on this Mac")
	if err := parse(fs, args, nil); err != nil {
		return err
	}
	all, err := runner.LoadAll(c.dataDir)
	if err != nil {
		return err
	}
	if len(all) == 0 {
		return errors.New("this Mac has no runner yet; run: runintosh setup")
	}
	if !c.isTTY() {
		return errors.New("workflows needs a terminal, so you can review the changes")
	}
	defer c.gh.Close()
	if err := c.moveJobs(all, *allowPublic); err != nil {
		return err
	}
	c.learnUnknown(all[0].Repo)
	return nil
}

// moveJobs lets the user pick jobs, shows the edits and opens a pull request.
func (c command) moveJobs(all []*runner.Runner, allowPublic bool) error {
	r := all[0] // the others have the same repository and labels
	if err := c.logIn(false); err != nil {
		return err
	}
	if err := c.checkRepo(r.Repo, allowPublic); err != nil {
		return err
	}
	onGitHub, err := c.onGitHub(r)
	if err != nil {
		return err
	}
	labels := defaultLabels(onGitHub.LabelNames())
	if len(labels) == 0 {
		return fmt.Errorf("the runner %s has no labels for jobs to ask for", r.Name)
	}
	repo, err := github.GetRepo(c.gh, r.Repo)
	if err != nil {
		return err
	}

	c.printf("Reading the workflows in %s...", r.Repo)
	// Pin one commit, so the edits can't undo a push made in the meantime.
	var head struct{ Object struct{ SHA string } }
	if err := c.gh.API("GET", "repos/"+r.Repo+"/git/ref/heads/"+repo.DefaultBranch, nil, &head); err != nil {
		if github.IsStatus(err, http.StatusNotFound) || github.IsStatus(err, http.StatusConflict) {
			return fmt.Errorf("%s has no commits yet", r.Repo)
		}
		return err
	}
	commit := head.Object.SHA
	files, order, err := c.readWorkflows(r.Repo, commit)
	if err != nil {
		return err
	}
	docker := workflow.DockerCheck(r.Repo, commit, func(repo, path, ref string) (string, error) {
		return github.ReadFile(c.gh, repo, path, ref)
	})
	var jobs []workflow.Job
	for _, name := range order {
		found, err := workflow.Parse(name, files[name], docker)
		if err != nil {
			c.printf("Skipping %v", err)
			continue
		}
		jobs = append(jobs, found...)
	}

	chosen, err := c.chooseJobs(jobs)
	if err != nil || len(chosen) == 0 {
		return err
	}
	edited := map[string]string{}
	c.printf("\nChanges to %s:", r.Repo)
	for _, name := range order {
		var mine []workflow.Job
		for _, j := range chosen {
			if j.File == name {
				mine = append(mine, j)
			}
		}
		if len(mine) == 0 {
			continue
		}
		text, changes, err := workflow.Rewrite(files[name], mine, labels)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		edited[name] = text
		c.printf("\n%s/%s", workflowDir, name)
		for _, ch := range changes {
			c.printf("  line %d\n  - %s\n  + %s", ch.Line, strings.TrimSpace(ch.Old), strings.TrimSpace(ch.New))
		}
	}
	c.printf("")
	ok, err := c.confirm("Open a pull request with these changes?", "Its checks may run on this Mac straight away, before you merge it.", true)
	if err != nil {
		return err
	}
	if !ok {
		return ErrCancelled
	}
	// Asked for only now, because it lets gh change any workflow.
	if err := c.gh.LogIn(github.ScopeWorkflow); err != nil {
		return err
	}
	url, err := c.openPullRequest(r, len(all), repo.DefaultBranch, commit, edited, chosen, labels)
	if err != nil {
		return err
	}
	c.printf("✓ Opened %s\nThe jobs move once you merge it. To cancel, close it.", url)
	c.learnMoved(r.Repo, chosen)
	return nil
}

// defaultLabels keeps the labels GitHub gives every runner of this kind, so a
// second Mac could share the work.
func defaultLabels(all []string) []string {
	var out []string
	for _, want := range []string{"self-hosted", "macOS", "OSX", "ARM64", "X64"} {
		if i := slices.IndexFunc(all, func(l string) bool { return strings.EqualFold(l, want) }); i >= 0 {
			out = append(out, all[i])
		}
	}
	return out
}

func (c command) readWorkflows(repo, commit string) (files map[string]string, order []string, err error) {
	var entries []struct{ Name, Type string }
	err = c.gh.API("GET", "repos/"+repo+"/contents/"+workflowDir+"?ref="+commit, nil, &entries)
	if err != nil && !github.IsStatus(err, http.StatusNotFound) {
		return nil, nil, err
	}
	files = map[string]string{}
	for _, e := range entries {
		if ext := path.Ext(e.Name); e.Type != "file" || ext != ".yml" && ext != ".yaml" {
			continue
		}
		if files[e.Name], err = github.ReadFile(c.gh, repo, workflowDir+"/"+e.Name, commit); err != nil {
			return nil, nil, err
		}
		order = append(order, e.Name)
	}
	return files, order, nil
}

// chooseJobs returns no jobs, and no error, if there are none to move.
func (c command) chooseJobs(jobs []workflow.Job) ([]workflow.Job, error) {
	var opts []prompt.Option
	var preselected []string
	byID := map[string]workflow.Job{}
	section := func(title string, kind workflow.Kind) {
		first := true
		for _, j := range jobs {
			if j.Kind != kind {
				continue
			}
			if first {
				c.printf("\n%s", title)
				first = false
			}
			line := "  " + j.File + " › " + j.Name
			if j.RunsOn != "" {
				line += " (" + j.RunsOn + ")"
			}
			if len(j.Notes) > 0 {
				line += ": " + strings.Join(j.Notes, "; ")
			}
			c.printf("%s", line)
		}
	}
	for _, kind := range []workflow.Kind{workflow.Movable, workflow.Risky} {
		for _, j := range jobs {
			if j.Kind != kind {
				continue
			}
			label := fmt.Sprintf("%s › %s (%s)", j.File, j.Name, j.RunsOn)
			if len(j.Notes) > 0 {
				label += " ⚠ " + strings.Join(j.Notes, "; ")
			} else {
				preselected = append(preselected, j.ID())
			}
			opts = append(opts, prompt.Option{Label: label, Value: j.ID()})
			byID[j.ID()] = j
		}
	}
	section("Already on a self-hosted runner:", workflow.Already)
	section("Can't run on this Mac:", workflow.Blocked)
	section("Change these yourself, if you want them here:", workflow.Manual)
	if len(opts) == 0 {
		c.printf("\nThere are no jobs that runintosh can move to this Mac.")
		return nil, nil
	}
	ids, err := c.ask.Multi("Which jobs should run on this Mac?", opts, preselected)
	if errors.Is(err, prompt.ErrAborted) {
		return nil, ErrCancelled
	}
	if err != nil {
		return nil, err
	}
	var chosen []workflow.Job
	for _, id := range ids {
		chosen = append(chosen, byID[id])
	}
	return chosen, nil
}

func (c command) openPullRequest(r *runner.Runner, atOnce int, base, commit string, edited map[string]string, jobs []workflow.Job, labels []string) (string, error) {
	repo := "repos/" + r.Repo
	type entry struct {
		Path    string `json:"path"`
		Mode    string `json:"mode"`
		Type    string `json:"type"`
		Content string `json:"content"`
	}
	var tree []entry
	for name, content := range edited {
		tree = append(tree, entry{Path: workflowDir + "/" + name, Mode: "100644", Type: "blob", Content: content})
	}
	var made struct{ SHA string }
	if err := c.gh.API("POST", repo+"/git/trees", map[string]any{"base_tree": commit, "tree": tree}, &made); err != nil {
		return "", err
	}
	title := "Run jobs on the self-hosted Mac " + r.Name
	if err := c.gh.API("POST", repo+"/git/commits", map[string]any{"message": title, "tree": made.SHA, "parents": []string{commit}}, &made); err != nil {
		return "", err
	}

	branch := ""
	for n := 1; ; n++ {
		branch = "runintosh/" + r.Name
		if n > 1 {
			branch += fmt.Sprintf("-%d", n)
		}
		err := c.gh.API("POST", repo+"/git/refs", map[string]any{"ref": "refs/heads/" + branch, "sha": made.SHA}, nil)
		if err == nil {
			break
		}
		// 422 usually means an earlier run made this branch.
		if !github.IsStatus(err, http.StatusUnprocessableEntity) || n == 20 {
			return "", err
		}
	}

	var pr struct {
		URL string `json:"html_url"`
	}
	if err := c.gh.API("POST", repo+"/pulls", map[string]any{
		"title": title, "head": branch, "base": base, "body": pullRequestBody(r, atOnce, jobs, labels),
	}, &pr); err != nil {
		_ = c.gh.API("DELETE", repo+"/git/refs/heads/"+branch, nil, nil)
		return "", err
	}
	return pr.URL, nil
}

func pullRequestBody(r *runner.Runner, atOnce int, jobs []workflow.Job, labels []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Moves these jobs to self-hosted runners labelled `%s`, such as `%s`:\n\n", strings.Join(labels, ", "), r.Name)
	for _, j := range jobs {
		fmt.Fprintf(&b, "- `%s` in `%s`, from `%s`", j.Name, j.File, j.RunsOn)
		if len(j.Notes) > 0 {
			fmt.Fprintf(&b, " (%s)", strings.Join(j.Notes, "; "))
		}
		b.WriteString("\n")
	}
	limit := "one job at a time"
	if atOnce > 1 {
		limit = fmt.Sprintf("up to %d jobs at once", atOnce)
	}
	fmt.Fprintf(&b, `
- **If the Mac is off or asleep, these jobs wait.** They don't fall back to GitHub's runners.
- This Mac runs %s, so jobs may queue.
- Files left by a job stay on the Mac for the next one.

To go back, revert this pull request.

Opened with [runintosh](https://github.com/calinbogdan/runintosh).
`, limit)
	return b.String()
}
