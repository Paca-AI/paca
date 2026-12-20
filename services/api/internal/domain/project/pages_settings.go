package projectdom

import (
	"fmt"
	"slices"
	"strings"
)

// Page IDs a project can hide from navigation through the "pages" key of
// Project.Settings (see ValidatePagesSettings).
const (
	PageTimeline = "timeline"
	PageBacklog  = "backlog"
	PageSprints  = "sprints"
	PageDocs     = "docs"
	PageFiles    = "files"
)

// PagesSettingsKey is the Project.Settings key that holds the pages setting.
const PagesSettingsKey = "pages"

// PageIDs returns the page IDs allowed in settings.pages.hidden, in the
// order the web app lists them.
func PageIDs() []string {
	return []string{PageTimeline, PageBacklog, PageSprints, PageDocs, PageFiles}
}

// ValidatePagesSettings checks the "pages" sub-object of a project's
// Settings map. The value has the shape {"hidden": ["timeline", ...]} and
// lists the pages the web app hides from navigation for everyone in the
// project. It is a display preference only: the API never denies a request
// because a page is hidden.
//
// Unlike ParseJevSettings, which degrades a bad shape to defaults on read,
// this runs on write so a client learns about a mistake instead of saving a
// value the web app would silently ignore. The rules:
//   - no "pages" key: nothing to check;
//   - "pages" must be an object whose only allowed key is "hidden";
//   - "hidden", if present, must be an array of strings, each one of
//     PageIDs, with no duplicates. An empty array is fine.
//
// Other Settings keys are not looked at. A failure wraps ErrSettingsInvalid
// and names the offending path.
func ValidatePagesSettings(settings map[string]any) error {
	raw, ok := settings[PagesSettingsKey]
	if !ok {
		return nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return settingsErr("pages must be an object")
	}
	for k := range m {
		if k != "hidden" {
			return settingsErr("pages.%s is not a known key; allowed: hidden", k)
		}
	}
	rawHidden, ok := m["hidden"]
	if !ok {
		return nil
	}
	var hidden []any
	switch v := rawHidden.(type) {
	case []any:
		hidden = v
	case []string:
		for _, s := range v {
			hidden = append(hidden, s)
		}
	default:
		return settingsErr("pages.hidden must be an array of page IDs")
	}
	allowed := PageIDs()
	seen := make(map[string]bool, len(hidden))
	for i, item := range hidden {
		id, ok := item.(string)
		if !ok {
			return settingsErr("pages.hidden[%d] must be a string", i)
		}
		if !slices.Contains(allowed, id) {
			return settingsErr("pages.hidden[%d] %q is not a page ID; allowed: %s", i, id, strings.Join(allowed, ", "))
		}
		if seen[id] {
			return settingsErr("pages.hidden[%d] %q is listed more than once", i, id)
		}
		seen[id] = true
	}
	return nil
}

func settingsErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrSettingsInvalid, fmt.Sprintf(format, args...))
}
