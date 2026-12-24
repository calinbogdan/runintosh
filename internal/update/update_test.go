package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func program(version string) string { return "#!/bin/sh\necho runintosh " + version + "\n" }

// site is a fake repository whose newest release is newest and contains contains.
func site(t *testing.T, newest, contains string, stable, tampered bool) string {
	t.Helper()
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	text := program(contains)
	if err := tw.WriteHeader(&tar.Header{Name: "runintosh", Mode: 0o755, Size: int64(len(text))}); err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(tw, text)
	tw.Close()
	gz.Close()
	sum := fmt.Sprintf("%x", sha256.Sum256(archive.Bytes()))
	if tampered {
		sum = strings.Repeat("0", 64)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path := r.URL.Path; {
		case path == "/releases/latest" && stable:
			http.Redirect(w, r, "/releases/tag/"+newest, http.StatusFound)
		case path == "/releases/latest":
			http.Redirect(w, r, "/releases", http.StatusFound)
		case path == "/releases" || path == "/releases/tag/"+newest:
		case path == "/releases.atom" && !stable:
			fmt.Fprintf(w, `<link href="https://github.com/x/y/releases/tag/%s"/><link href="https://github.com/x/y/releases/tag/v0.0.1"/>`, newest)
		case path == "/releases/download/"+newest+"/checksums.txt":
			fmt.Fprintf(w, "%s  runintosh_darwin_arm64.tar.gz\n%s  runintosh_darwin_amd64.tar.gz\n", sum, sum)
		case strings.HasPrefix(path, "/releases/download/"+newest+"/runintosh_darwin_"):
			w.Write(archive.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestUpdate(t *testing.T) {
	for name, tc := range map[string]struct {
		version, newest, contains string
		stable, tampered          bool
		dir                       string
		updated                   bool
		want                      string
	}{
		"pre-release":    {version: "v0.2.9", newest: "v0.2.10", updated: true, want: "from v0.2.9 to v0.2.10"},
		"stable":         {version: "v0.2.9", newest: "v1.0.0", stable: true, updated: true, want: "to v1.0.0"},
		"current":        {version: "v0.2.1", newest: "v0.2.1", want: "up to date"},
		"never older":    {version: "v1.1.0-rc.1", newest: "v1.0.0", stable: true, want: "up to date"},
		"tampered":       {version: "v0.2.0", newest: "v0.2.1", tampered: true, want: "checksum"},
		"wrong contents": {version: "v0.2.0", newest: "v0.2.1", contains: "v0.1.0", want: "the download is runintosh v0.1.0"},
		"source build":   {version: "dev", newest: "v0.2.1", want: "isn't a release"},
		"Homebrew":       {version: "v0.2.0", newest: "v0.2.1", dir: "Cellar/runintosh/bin", want: "brew upgrade"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), tc.dir)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(dir, "runintosh")
			if err := os.WriteFile(bin, []byte("old"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.contains == "" {
				tc.contains = tc.newest
			}
			out := &bytes.Buffer{}
			err := command{ctx: context.Background(), version: tc.version, program: bin, out: out,
				repoURL: site(t, tc.newest, tc.contains, tc.stable, tc.tampered)}.run(nil)
			if said := fmt.Sprint(out, err); !strings.Contains(said, tc.want) {
				t.Fatalf("got %q, want %q", said, tc.want)
			}
			want := "old"
			if tc.updated {
				want = program(tc.newest)
			}
			if got, _ := os.ReadFile(bin); string(got) != want {
				t.Fatalf("program is now %q", got)
			}
			if left, _ := os.ReadDir(dir); len(left) != 1 {
				t.Fatalf("left behind: %v", left)
			}
		})
	}
}
