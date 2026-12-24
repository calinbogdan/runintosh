package workflow

import (
	"errors"
	"strings"
	"testing"
)

const sample = `name: CI
on: [push]
jobs:
  mac:
    runs-on: macos-latest # Xcode
    steps:
      - uses: actions/checkout@v7
      - run: xcodebuild test
  "quoted é":
    name: Quoted
    runs-on: "macos-26"
    steps: [{run: make}]
  flow: {name: "né", runs-on: 'macos-15-intel', steps: [{run: "sudo xcode-select -s /x"}]}
  linux:
    runs-on: ubuntu-latest
    steps:
      - run: sudo apt-get install -y jq
  docker-action:
    runs-on: ubuntu-latest
    steps: [{uses: some/docker@v1}]
  services:
    runs-on: ubuntu-latest
    services: {db: {image: postgres}}
    steps: [{run: make}]
  container:
    runs-on: ubuntu-latest
    container: node:24
    steps: [{run: make}]
  windows:
    runs-on: windows-latest
    steps: [{run: make}]
  matrix:
    strategy: {matrix: {os: [macos-26, macos-15]}}
    runs-on: ${{ matrix.os }}
    steps: [{run: make}]
  mine:
    runs-on: [self-hosted, linux]
    steps: [{run: make}]
  called:
    uses: ./.github/workflows/other.yml
  group:
    runs-on: {group: big}
    steps: [{run: make}]
  unknown:
    runs-on: macos-latest
    steps: [{uses: private/action@v1}]
`

func fakeDocker(a string) (bool, error) {
	if a == "private/action@v1" {
		return false, errors.New("not found")
	}
	return a == "some/docker@v1", nil
}

func parse(t *testing.T, content string) map[string]Job {
	t.Helper()
	jobs, err := Parse("ci.yml", content, fakeDocker)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]Job{}
	for _, j := range jobs {
		m[j.Name] = j
	}
	return m
}

func TestParse(t *testing.T) {
	jobs := parse(t, sample)
	for name, want := range map[string]struct {
		kind Kind
		note string
	}{
		"mac":           {Movable, ""},
		"quoted é":      {Movable, ""},
		"flow":          {Movable, "sudo"},
		"linux":         {Risky, "apt"},
		"docker-action": {Blocked, "some/docker@v1 runs in Docker"},
		"services":      {Blocked, "service containers"},
		"container":     {Blocked, "container"},
		"windows":       {Blocked, "Windows"},
		"matrix":        {Manual, "worked out"},
		"mine":          {Already, ""},
		"called":        {Manual, "another workflow"},
		"group":         {Manual, "plain label"},
		"unknown":       {Movable, "couldn't check"},
	} {
		j, ok := jobs[name]
		notes := strings.Join(j.Notes, "; ")
		if !ok || j.Kind != want.kind || !strings.Contains(notes, want.note) || want.note == "" && notes != "" {
			t.Errorf("%s: got kind %d, notes %q", name, j.Kind, notes)
		}
	}
}

func TestRewriteTouchesOnlyChosenJobs(t *testing.T) {
	labels := []string{"self-hosted", "macOS", "ARM64"}
	for _, eol := range []string{"\n", "\r\n"} {
		content := strings.ReplaceAll(sample, "\n", eol)
		jobs := parse(t, content)
		got, changes, err := Rewrite(content, []Job{jobs["mac"], jobs["quoted é"], jobs["flow"]}, labels)
		if err != nil {
			t.Fatal(err)
		}
		want := strings.NewReplacer(
			"macos-latest # Xcode", "[self-hosted, macOS, ARM64] # Xcode",
			`"macos-26"`, "[self-hosted, macOS, ARM64]",
			"'macos-15-intel'", "[self-hosted, macOS, ARM64]",
		).Replace(content)
		if got != want {
			t.Fatalf("got:\n%s", got)
		}
		if len(changes) != 3 || changes[0] != (Change{5, "    runs-on: macos-latest # Xcode", "    runs-on: [self-hosted, macOS, ARM64] # Xcode"}) {
			t.Fatalf("got %+v", changes)
		}
	}
}

func TestRewriteRefuses(t *testing.T) {
	jobs := parse(t, sample)
	for _, name := range []string{"matrix", "docker-action", "mine"} {
		if _, _, err := Rewrite(sample, []Job{jobs[name]}, []string{"self-hosted"}); err == nil {
			t.Errorf("%s was edited", name)
		}
	}
	shared := `jobs:
  a: &base
    runs-on: macos-latest
    steps: [{run: make}]
  b: *base
`
	if _, _, err := Rewrite(shared, []Job{parse(t, shared)["a"]}, []string{"self-hosted"}); err == nil {
		t.Error("an edit that also changes job b was accepted")
	}
}

func TestDockerCheck(t *testing.T) {
	files := map[string]string{
		"a/docker@v1:action.yml":        "runs: {using: docker, image: Dockerfile}",
		"a/node@v1:action.yaml":         "runs: {using: node24, main: x.js}",
		"a/mono@v1:sub/action.yml":      "runs: {using: composite, steps: [{run: ls}, {uses: a/docker@v1}]}",
		"me/app@sha:tools/x/action.yml": "runs: {using: composite, steps: [{uses: a/node@v1}]}",
	}
	check := DockerCheck("me/app", "sha", func(repo, path, ref string) (string, error) {
		if s, ok := files[repo+"@"+ref+":"+path]; ok {
			return s, nil
		}
		return "", errors.New("missing")
	})
	for action, want := range map[string]bool{
		"docker://alpine": true, "a/docker@v1": true, "a/mono/sub@v1": true, "a/node@v1": false, "./tools/x": false,
	} {
		if got, err := check(action); got != want || err != nil {
			t.Errorf("%s: got %v, %v", action, got, err)
		}
	}
	if _, err := check("gone/action@v1"); err == nil {
		t.Error("an unreadable action should be reported")
	}
}
