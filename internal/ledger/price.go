package ledger

import (
	"regexp"
	"strings"
	"time"
)

// GitHub's prices for its own runners, in thousandths of a dollar per minute.
// Checked 2026-12-24 against
// https://docs.github.com/en/billing/reference/actions-runner-pricing
var prices = []struct {
	label *regexp.Regexp
	rate  int64
}{
	{regexp.MustCompile(`^macos-(latest|\d+)-large$`), 77},
	{regexp.MustCompile(`^macos-(latest|\d+)-xlarge$`), 102},
	{regexp.MustCompile(`^(macos-(latest|\d+)(-intel)?|xcode-\d+)$`), macRate},
	{regexp.MustCompile(`^ubuntu-slim$`), 2},
	{regexp.MustCompile(`^ubuntu-(latest|\d\d\.\d\d)-arm$`), 5},
	{regexp.MustCompile(`^ubuntu-(latest|\d\d\.\d\d)$`), 6},
	{regexp.MustCompile(`^windows-(latest|20\d\d|11)(-arm|-vs\d+)?$`), 10},
}

// macRate is the price of a standard Mac, and the guess for unknown runners.
const macRate = 62

// rateOf looks up a runs-on label. Organisations name their larger runners
// themselves, so not every label has a known price.
func rateOf(label string) (rate int64, ok bool) {
	label = strings.ToLower(label)
	for _, p := range prices {
		if p.label.MatchString(label) {
			return p.rate, true
		}
	}
	return 0, false
}

// cost is in thousandths of a dollar. GitHub rounds each job up to a whole minute.
func cost(d time.Duration, rate int64) int64 {
	return max(1, int64((d+time.Minute-1)/time.Minute)) * rate
}
