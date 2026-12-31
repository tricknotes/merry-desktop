package builds

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

const masked = "xxxxx"

var (
	secretName = regexp.MustCompile(`(?i)password|passwd|passphrase|secret|token|credential|api_?key|access_?key|private_?key`)
	// The user part may be the token: https://TOKEN:x-oauth-basic@host.
	urlUser = regexp.MustCompile(`(?i)(https?://)[^\s/@"'<>]+@`)
	// https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/about-authentication-to-github#githubs-token-formats
	githubToken = regexp.MustCompile(`\b(?:gh[pousr]_|github_pat_)[A-Za-z0-9_]{16,}`)
)

// masker hides credentials in what a build wrote. BuildKit puts the values of
// build args into the names of the steps, and a step may print them.
func (r record) masker() func(string) string {
	var values []string
	for _, a := range r.BuildArgs {
		// Short ones are flags such as "true", and would hide unrelated text.
		if v := strings.TrimSpace(a.Value); len(v) >= 6 && secretName.MatchString(a.Name) {
			// Step names have their white space changed.
			values = append(values, v, tidy(v))
		}
	}
	// A value may contain another one.
	slices.SortFunc(values, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	return func(s string) string {
		for _, v := range values {
			s = strings.ReplaceAll(s, v, masked)
		}
		s = urlUser.ReplaceAllString(s, "${1}"+masked+"@")
		return githubToken.ReplaceAllString(s, masked)
	}
}
