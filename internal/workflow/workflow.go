// Package workflow finds the jobs in GitHub Actions workflows that could move to
// a self-hosted Mac, and edits their runs-on lines.
package workflow

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Kind says whether a job can move.
type Kind int

const (
	// Movable jobs already run on macOS.
	Movable Kind = iota
	// Risky jobs can be moved but were written for Linux.
	Risky
	// Blocked jobs can't work on a self-hosted Mac.
	Blocked
	// Manual jobs may work, but their runs-on is not safe to edit automatically.
	Manual
	// Already means the job uses a self-hosted runner.
	Already
)

// Job is one job in a workflow file.
type Job struct {
	File, Name string
	RunsOn     string
	Kind       Kind
	// Notes explain the Kind and warn about steps that may need attention.
	Notes []string

	// Where the runs-on value is: line and column count from 0, in characters.
	line, column int
	source       string
}

// ID identifies the job across files.
func (j Job) ID() string { return j.File + ":" + j.Name }

// UsesDocker reports whether an action, as written after "uses:", needs Docker.
type UsesDocker func(action string) (bool, error)

var (
	apt  = regexp.MustCompile(`\bapt(-get)?\s+(-\S+\s+)*(install|update)\b`)
	sudo = regexp.MustCompile(`(^|[\s;&|(])sudo\s`)
)

type jobSpec struct {
	Uses      string
	Container any
	Services  any
	Steps     []struct{ Uses, Run string }
}

// Parse lists the jobs in a workflow file, in order.
func Parse(file, content string, docker UsesDocker) ([]Job, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if len(doc.Content) == 0 {
		return nil, nil
	}
	jobs := child(doc.Content[0], "jobs")
	if jobs == nil || jobs.Kind != yaml.MappingNode {
		return nil, nil
	}
	var out []Job
	for i := 0; i+1 < len(jobs.Content); i += 2 {
		node := jobs.Content[i+1]
		job := Job{File: file, Name: jobs.Content[i].Value}
		var spec jobSpec
		if err := node.Decode(&spec); err != nil {
			job.Kind, job.Notes = Manual, []string{"runintosh can't read this job"}
			out = append(out, job)
			continue
		}
		if spec.Uses != "" {
			job.Kind, job.Notes = Manual, []string{"it calls another workflow, " + spec.Uses + ", which chooses the runner"}
			out = append(out, job)
			continue
		}
		locate(&job, child(node, "runs-on"), content)
		inspect(&job, spec, docker)
		out = append(out, job)
	}
	return out, nil
}

// locate reads runs-on and decides the job's Kind from it alone.
func locate(job *Job, value *yaml.Node, content string) {
	manual := func(why string) { job.Kind, job.Notes = Manual, append(job.Notes, why) }
	if value == nil {
		manual("it has no runs-on of its own")
		return
	}
	var labels []string
	if value.Kind == yaml.SequenceNode && value.Decode(&labels) == nil {
		job.RunsOn = strings.Join(labels, ", ")
		if slices.ContainsFunc(labels, func(l string) bool { return strings.EqualFold(l, "self-hosted") }) {
			job.Kind = Already
			return
		}
		manual("its runs-on is a list")
		return
	}
	if value.Kind != yaml.ScalarNode {
		manual("its runs-on isn't a plain label")
		return
	}
	job.RunsOn = value.Value
	label := strings.ToLower(value.Value)
	switch {
	case strings.Contains(label, "${{"):
		manual("its runs-on is worked out when the workflow runs")
		return
	case label == "self-hosted":
		job.Kind = Already
		return
	case strings.HasPrefix(label, "macos-"):
		job.Kind = Movable
	case strings.HasPrefix(label, "ubuntu-"):
		job.Kind = Risky
		job.Notes = append(job.Notes, "written for Linux")
	case strings.HasPrefix(label, "windows-"):
		job.Kind, job.Notes = Blocked, append(job.Notes, "it needs Windows")
	default:
		manual("runintosh doesn't know the runner " + value.Value)
		return
	}

	// Check the text is where the parser says before promising to edit it.
	job.line, job.column = value.Line-1, value.Column-1
	lines := strings.Split(content, "\n")
	if value.Anchor == "" && job.line < len(lines) {
		line := []rune(lines[job.line])
		for _, source := range []string{value.Value, `"` + value.Value + `"`, `'` + value.Value + `'`} {
			if job.column <= len(line) && strings.HasPrefix(string(line[job.column:]), source) {
				job.source = source
				return
			}
		}
	}
	if job.Kind != Blocked {
		manual("its runs-on is written in an unusual way")
	}
}

// inspect looks at what the job does.
func inspect(job *Job, spec jobSpec, docker UsesDocker) {
	if job.Kind == Already {
		return
	}
	block := func(why string) { job.Kind, job.Notes = Blocked, append(job.Notes, why) }
	if spec.Container != nil {
		block("it runs in a container, which needs Linux")
	}
	if spec.Services != nil {
		block("it uses service containers, which need Linux")
	}
	var usesSudo, usesApt bool
	checked := map[string]bool{}
	for _, step := range spec.Steps {
		usesSudo = usesSudo || sudo.MatchString(step.Run)
		usesApt = usesApt || apt.MatchString(step.Run)
		if step.Uses == "" || checked[step.Uses] {
			continue
		}
		checked[step.Uses] = true
		needsDocker, err := docker(step.Uses)
		if needsDocker {
			block(step.Uses + " runs in Docker, which needs Linux")
		} else if err != nil && job.Kind != Blocked {
			job.Notes = append(job.Notes, "couldn't check whether "+step.Uses+" works on a Mac")
		}
	}
	if job.Kind == Blocked {
		return
	}
	if usesApt {
		job.Notes = append(job.Notes, "uses apt, which macOS doesn't have")
	} else if usesSudo {
		job.Notes = append(job.Notes, "uses sudo, which needs a password on your Mac")
	}
	if strings.HasSuffix(job.RunsOn, "-intel") || strings.HasSuffix(job.RunsOn, "-large") {
		job.Notes = append(job.Notes, "runs on an Intel Mac today")
	}
}

// Change is one edited line. Line counts from 1.
type Change struct {
	Line     int
	Old, New string
}

// Rewrite points the given jobs, which must come from Parse with this content,
// at a runner with the given labels.
func Rewrite(content string, jobs []Job, labels []string) (string, []Change, error) {
	lines := strings.Split(content, "\n")
	target := "[" + strings.Join(labels, ", ") + "]"
	var changes []Change
	for _, j := range jobs {
		if j.source == "" || j.Kind != Movable && j.Kind != Risky {
			return "", nil, fmt.Errorf("%s can't be edited automatically", j.ID())
		}
		old := lines[j.line]
		line := []rune(old)
		lines[j.line] = string(line[:j.column]) + target + strings.TrimPrefix(string(line[j.column:]), j.source)
		changes = append(changes, Change{Line: j.line + 1, Old: strings.TrimSuffix(old, "\r"), New: strings.TrimSuffix(lines[j.line], "\r")})
	}
	edited := strings.Join(lines, "\n")
	if err := onlyRunsOnChanged(content, edited, jobs, labels); err != nil {
		return "", nil, err
	}
	return edited, changes, nil
}

// onlyRunsOnChanged compares what the two files mean, so that no slip in the text
// editing, or a job shared through a YAML alias, can alter anything else.
func onlyRunsOnChanged(before, after string, jobs []Job, labels []string) error {
	failed := errors.New("editing the workflow would change more than the chosen jobs")
	var want, got map[string]any
	if yaml.Unmarshal([]byte(before), &want) != nil || yaml.Unmarshal([]byte(after), &got) != nil {
		return failed
	}
	list := make([]any, len(labels))
	for i, l := range labels {
		list[i] = l
	}
	all, ok := want["jobs"].(map[string]any)
	if !ok {
		return failed
	}
	for _, j := range jobs {
		job, ok := all[j.Name].(map[string]any)
		if !ok {
			return failed
		}
		job["runs-on"] = list
	}
	if !reflect.DeepEqual(want, got) {
		return failed
	}
	return nil
}

func child(node *yaml.Node, key string) *yaml.Node {
	if node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}
