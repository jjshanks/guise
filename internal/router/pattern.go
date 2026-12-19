package router

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/net/idna"

	"guise/internal/config"
)

// ValidatePattern gives the editor the same diagnostics as routing.
func ValidatePattern(r config.Rule) error {
	_, err := compilePattern(r)
	return err
}

// A nil predicate leaves only the source constraint to check (§5.4).
func compilePattern(r config.Rule) (func(string) bool, error) {
	mode, pattern := r.MatchMode(), r.Pattern
	switch mode {
	case "regex", "host", "prefix", "wildcard":
	default:
		return nil, fmt.Errorf("unknown match mode %q", mode)
	}
	if pattern == "" {
		return nil, nil
	}
	if mode != "regex" && strings.IndexFunc(pattern, unicode.IsControl) >= 0 {
		return nil, errors.New("control character in pattern")
	}
	switch mode {
	case "host":
		return compileHost(pattern)
	case "prefix":
		return func(raw string) bool { return strings.HasPrefix(raw, pattern) }, nil
	case "wildcard":
		// Quote first so only the two glob operators have special meaning.
		glob := strings.NewReplacer(`\*`, ".*", `\?`, ".").Replace(regexp.QuoteMeta(pattern))
		pattern = `(?s)\A` + glob + `\z`
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	return re.MatchString, nil
}

// Permit intranet underscores by checking the ASCII alphabet ourselves.
var hostLookup = idna.New(idna.MapForLookup(), idna.BidiRule(),
	idna.StrictDomainName(false), idna.VerifyDNSLength(true))

func normalizeHost(host string) (string, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.String(), nil
	}
	ascii, err := hostLookup.ToASCII(host)
	if err != nil {
		return "", err
	}
	for _, c := range ascii {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("._-", c)) {
			return "", fmt.Errorf("invalid hostname character %q", c)
		}
	}
	return strings.TrimSuffix(ascii, "."), nil
}

// Stop before the path, query or fragment so malformed escapes there don't
// prevent net/url from parsing the host, userinfo and port.
var urlAuthority = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9+.\-]*:)?//[^/?#]+`)

func compileHost(pattern string) (func(string) bool, error) {
	want, err := normalizeHost(pattern)
	if err != nil {
		return nil, err
	}
	wantIP, _ := netip.ParseAddr(want)
	return func(raw string) bool {
		u, err := url.Parse(urlAuthority.FindString(strings.TrimSpace(raw)))
		if err != nil || u.Hostname() == "" {
			return false
		}
		host, err := normalizeHost(u.Hostname())
		if err != nil {
			return false
		}
		hostIP, _ := netip.ParseAddr(host)
		if wantIP.IsValid() || hostIP.IsValid() {
			return wantIP == hostIP
		}
		return host == want || strings.HasSuffix(host, "."+want)
	}, nil
}
