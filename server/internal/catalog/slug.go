package catalog

import (
	"regexp"
	"strings"
)

// slugRe strips non-alphanumeric characters for slug derivation.
var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(label, fallback string) string {
	slug := slugRe.ReplaceAllString(strings.ToLower(label), "-")

	slug = strings.Trim(slug, "-")
	if slug == "" {
		return fallback
	}

	return slug
}
