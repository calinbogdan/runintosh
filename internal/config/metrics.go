package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ErrMetricsNeedRunner refuses metrics where there is nothing to measure.
var ErrMetricsNeedRunner = errors.New("metrics need a runner that runs directly on this Mac")

// ValidateEndpoint checks the full URL that metrics are sent to.
func ValidateEndpoint(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return errors.New("the metrics URL must be a full http or https URL, such as https://example.com/v1/metrics")
	}
	return nil
}

// Unencrypted reports whether readings sent to a valid endpoint leave this Mac
// without encryption.
func Unencrypted(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || strings.EqualFold(u.Hostname(), "localhost") {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return ip == nil || !ip.IsLoopback()
}

// Redacted is a valid endpoint without the parts that may hold a key.
func Redacted(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "the metrics URL"
	}
	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
	return u.String()
}

var headerName = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")

// ParseHeaders reads OTel's name=value,name=value form. Its errors never quote
// the input, which holds a key.
func ParseHeaders(s string) (map[string]string, error) {
	invalid := func(n int) error {
		return fmt.Errorf("header %d must look like name=value; separate headers with commas", n)
	}
	headers := map[string]string{}
	if strings.TrimSpace(s) == "" {
		return headers, nil
	}
	for i, pair := range strings.Split(s, ",") {
		name, value, ok := strings.Cut(pair, "=")
		name = strings.TrimSpace(name)
		if !ok || !headerName.MatchString(name) {
			return nil, invalid(i + 1)
		}
		// As OTel does, values may be percent-encoded, to hold a comma for one.
		value, err := url.PathUnescape(strings.TrimSpace(value))
		if err != nil || strings.ContainsFunc(value, func(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }) {
			return nil, invalid(i + 1)
		}
		headers[name] = value
	}
	return headers, nil
}

// HeadersPath is the file beside the config that holds the metrics headers.
func HeadersPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "metrics-headers")
}

// LoadHeaders returns the saved headers, or "" if there are none.
func LoadHeaders(configPath string) (string, error) {
	data, err := os.ReadFile(HeadersPath(configPath))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(data)), err
}

// SaveHeaders replaces the saved headers with a file that only the user can
// read. With "" it removes them.
func SaveHeaders(configPath, headers string) error {
	path := HeadersPath(configPath)
	if headers == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return replace(path, []byte(headers+"\n"))
}
