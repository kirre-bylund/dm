package plan

import (
	"fmt"
	"net/url"
)

// A link is one URL per unit, which is what a pull request is. Generic on
// purpose: GitHub, GitLab, Forgejo, a review doc, a dashboard. The tool never
// parses it, so no forge gets special treatment.

// CheckLink refuses anything that is not http or https. A view that opens
// whatever string a plan or a lane wrote would happily launch file:// or worse.
func CheckLink(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("link needs a url")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%q is not a url: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%q must be http or https, not %q", raw, u.Scheme)
	}
	if u.Host == "" {
		return "", fmt.Errorf("%q has no host", raw)
	}
	return u.String(), nil
}

// SetLink records the url, or clears it. The empty string clears.
func (s *State) SetLink(unit, raw string) error {
	u := s.Units[unit]
	if raw == "" {
		u.Link = ""
		s.Units[unit] = u
		return nil
	}
	link, err := CheckLink(raw)
	if err != nil {
		return err
	}
	u.Link = link
	if u.At == "" {
		u.At = Now()
	}
	s.Units[unit] = u
	return nil
}
