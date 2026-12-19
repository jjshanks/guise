package router

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"unicode"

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

var hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func compileHost(pattern string) (func(string) bool, error) {
	want := strings.TrimSuffix(strings.ToLower(pattern), ".")
	ip, err := netip.ParseAddr(want)
	if err != nil {
		for label := range strings.SplitSeq(want, ".") {
			if len(want) > 253 || !hostLabel.MatchString(label) {
				return nil, errors.New("enter a hostname without scheme, port or path")
			}
		}
	}
	return func(raw string) bool {
		u, err := url.Parse(raw)
		if err != nil {
			return false
		}
		host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
		addr, err := netip.ParseAddr(host)
		if ip.IsValid() || err == nil {
			return ip == addr
		}
		return host == want || strings.HasSuffix(host, "."+want)
	}, nil
}
