package github

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGH behaves like gh, keeping its login in a file next to it.
const fakeGH = `#!/bin/bash
dir=$(dirname "$0")
echo "$*" >> "$dir/calls"
case "$*" in
"api -i user")
  [ -f "$dir/scopes" ] || { echo "To get started with GitHub CLI, please run: gh auth login" >&2; exit 4; }
  printf 'HTTP/2.0 200 OK\r\nX-Oauth-Scopes: %s\r\n\r\n{"login":"me"}' "$(cat "$dir/scopes")";;
"auth login"*) printf 'repo, gist' > "$dir/scopes"; echo "code: ABCD-1234" >&2;;
"auth refresh"*) printf 'repo, gist, workflow' > "$dir/scopes";;
"auth logout"*) rm "$dir/scopes";;
"api --method POST echo --input -") cat;;
*) echo '{"message":"Not Found"}'; echo "gh: Not Found (HTTP 404)" >&2; exit 1;;
esac
`

func client(t *testing.T, scopes string) (*Client, string, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "gh")
	if err := os.WriteFile(bin, []byte(fakeGH), 0o755); err != nil {
		t.Fatal(err)
	}
	if scopes != "" {
		if err := os.WriteFile(filepath.Join(dir, "scopes"), []byte(scopes), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := &bytes.Buffer{}
	return &Client{
		ctx: context.Background(), out: out,
		find: func(bool) (string, error) { return bin, nil },
		open: func(string) error { return nil },
	}, dir, out
}

func calls(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestOwnLoginIsRemovedEvenAfterCtrlC(t *testing.T) {
	c, dir, out := client(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	c.ctx = ctx
	if err := c.LogIn(ScopeWorkflow); err != nil {
		t.Fatal(err)
	}
	if c.KeptLogin() || !strings.Contains(out.String(), "ABCD-1234") || !strings.Contains(calls(t, dir), "auth refresh") {
		t.Fatalf("calls:\n%s", calls(t, dir))
	}
	cancel()
	c.Close()
	if _, err := os.Stat(filepath.Join(dir, "scopes")); err == nil {
		t.Fatalf("still logged in:\n%s", out)
	}
}

func TestEarlierLoginIsKept(t *testing.T) {
	c, dir, _ := client(t, "repo, workflow")
	if err := c.LogIn(ScopeWorkflow); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if !c.KeptLogin() || strings.Contains(calls(t, dir), "auth") {
		t.Fatalf("calls:\n%s", calls(t, dir))
	}
}

func TestAPI(t *testing.T) {
	c, _, _ := client(t, "repo")
	if user, err := c.User(); err != nil || user != "me" {
		t.Fatalf("got %q, %v", user, err)
	}
	var got map[string]string
	if err := c.API("POST", "echo", map[string]string{"a": "b"}, &got); err != nil || got["a"] != "b" {
		t.Fatalf("got %v, %v", got, err)
	}
	err := c.API("GET", "missing", nil, nil)
	var e *Error
	if !IsStatus(err, 404) || !errors.As(err, &e) {
		t.Fatalf("got %v", err)
	}
}
