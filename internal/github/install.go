package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/calinbogdan/runintosh/internal/download"
)

const latestGH = "https://api.github.com/repos/cli/cli/releases/latest"

// find returns the gh on PATH, or else the copy in dir. If there is neither, it
// installs one into dir or returns "".
func find(ctx context.Context, dir string, install bool, out io.Writer) (string, error) {
	if p, err := exec.LookPath("gh"); err == nil {
		return p, nil
	}
	own := filepath.Join(dir, "gh")
	if _, err := os.Stat(own); err == nil {
		return own, nil
	}
	if !install {
		return "", nil
	}
	fmt.Fprintln(out, "Downloading gh, GitHub's command line tool...")
	if err := installGH(ctx, latestGH, own); err != nil {
		return "", fmt.Errorf("installing gh: %w", err)
	}
	return own, nil
}

func installGH(ctx context.Context, releaseURL, dst string) error {
	var release struct {
		Assets []struct {
			Name   string
			Digest string
			URL    string `json:"browser_download_url"`
		}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, "GET", releaseURL, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", releaseURL, resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return err
	}
	for _, a := range release.Assets {
		if !strings.HasSuffix(a.Name, "_macOS_"+runtime.GOARCH+".zip") {
			continue
		}
		sum, ok := strings.CutPrefix(a.Digest, "sha256:")
		if !ok {
			return errors.New("its release has no checksum")
		}
		return extractGH(ctx, a.URL, sum, dst)
	}
	return errors.New("its latest release has no download for this Mac")
}

func extractGH(ctx context.Context, url, sum, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dst), ".gh-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	archive := filepath.Join(tmp, "gh.zip")
	if err := download.File(ctx, url, sum, archive); err != nil {
		return err
	}
	if out, err := exec.CommandContext(ctx, "/usr/bin/ditto", "-xk", archive, tmp).CombinedOutput(); err != nil {
		return fmt.Errorf("unpacking: %w: %s", err, out)
	}
	found, err := filepath.Glob(filepath.Join(tmp, "*", "bin", "gh"))
	if err != nil || len(found) != 1 {
		return errors.New("the download doesn't contain gh")
	}
	return os.Rename(found[0], dst)
}
