// Package imageref matches container image references against the operator's
// ENVIRONMENT_ALLOWED_IMAGES list. services/api and services/agent-runner are
// separate modules and each carry a copy of this file: keep them identical.
package imageref

import (
	"fmt"
	"strings"

	"github.com/distribution/reference"
)

// Allowed reports whether ref matches one of patterns. References are compared
// in their normalized form ("nginx" is "docker.io/library/nginx"), the way the
// container runtime resolves them. A pattern is one of:
//
//	registry.example.com/team/*      any repository below that path
//	registry.example.com/team/app    any tag or digest of that repository
//	registry.example.com/team/app:1  exactly that reference
func Allowed(ref string, patterns []string) bool {
	named, err := reference.ParseNormalizedNamed(ref)
	if err != nil {
		return false
	}
	full := reference.TagNameOnly(named).String()
	for _, p := range patterns {
		if prefix, ok := strings.CutSuffix(p, "/*"); ok {
			if dir, err := directory(prefix); err == nil && strings.HasPrefix(named.Name(), dir) {
				return true
			}
			continue
		}
		want, err := reference.ParseNormalizedNamed(p)
		if err != nil {
			continue
		}
		if reference.IsNameOnly(want) {
			if named.Name() == want.Name() {
				return true
			}
		} else if full == want.String() {
			return true
		}
	}
	return false
}

// Validate returns an error naming the first pattern Allowed could never match,
// so a typo stops the service at startup instead of refusing every image.
func Validate(patterns []string) error {
	for _, p := range patterns {
		var err error
		if prefix, ok := strings.CutSuffix(p, "/*"); ok {
			_, err = directory(prefix)
		} else {
			_, err = reference.ParseNormalizedNamed(p)
		}
		if err != nil {
			return fmt.Errorf("invalid image pattern %q: %w", p, err)
		}
	}
	return nil
}

// directory normalizes the part of a "/*" pattern before the wildcard, with a
// trailing slash so "team/*" never matches "team-other/app".
func directory(prefix string) (string, error) {
	const leaf = "/x"
	named, err := reference.ParseNormalizedNamed(prefix + leaf)
	if err != nil {
		return "", err
	}
	if !reference.IsNameOnly(named) {
		return "", reference.ErrReferenceInvalidFormat
	}
	return strings.TrimSuffix(named.Name(), leaf) + "/", nil
}
