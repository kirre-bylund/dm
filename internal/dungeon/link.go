package dungeon

import (
	"dm/internal/plan"
	"github.com/cli/browser"
)

// A link is one URL per unit, which is what a pull request is. Generic on
// purpose: GitHub, GitLab, Forgejo, a review doc, a dashboard. The tool never
// parses it, so no forge gets special treatment.

// openURL hands the url to the desktop through cli/browser, which knows the
// opener on linux, macOS and Windows. The view never fetches anything itself:
// the browser is the right place for a pull request.
func openURL(raw string) error {
	if _, err := plan.CheckLink(raw); err != nil {
		return err
	}
	return browser.OpenURL(raw)
}

// linkMark is the row's hint that a unit has a link, without moving any column
// that another row depends on.
func linkMark(u plan.UnitRow) string {
	if u.Link != "" {
		return "↗ "
	}
	return ""
}
