package planweb

import (
	"path/filepath"
	"regexp"
	"strings"

	"dm/internal/plan"
)

// routeKey is how one encounter is addressed by a URL: the plan's project, else
// the checkout's folder name, and the plan's encounter name. Both are slugged,
// so a name with a space or a slash still has one address.
type routeKey struct {
	Project   string
	Encounter string
}

func (k routeKey) String() string { return "/plan/" + k.Project + "/" + k.Encounter }

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// slug is the URL form of a name: lowercase letters, digits and single hyphens.
func slug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = slugRe.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

// keyOf is the route a plan answers at. A plan that names no project belongs to
// its checkout's folder, which is the rule the rail groups by.
func keyOf(planPath string, p plan.Plan) routeKey {
	project := p.Project
	if project == "" {
		project = filepath.Base(repoDir(planPath))
	}
	if project == "" || project == "." || project == string(filepath.Separator) {
		project = "plan"
	}
	name := p.Encounter
	if name == "" {
		name = filepath.Base(repoDir(planPath))
	}
	return routeKey{Project: slug(project), Encounter: slug(name)}
}

// repoDir is the checkout a plan file describes: the directory above the
// .dungeon tree, whether the plan is the default one or a named encounter.
func repoDir(planPath string) string {
	dir := filepath.Dir(planPath)
	for {
		if filepath.Base(dir) == ".dungeon" {
			return filepath.Dir(dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir
		}
		dir = parent
	}
}

// modelKey is the pair the fleet model folds an encounter on: the plan's repo
// field and its encounter name. It is how a fleet row finds its route.
type modelKey struct {
	Repo      string
	Encounter string
}

// modelKeyOf is one row's or one plan's model key. A plan that names no repo is
// keyed by its own path, which is what the model does with it.
func modelKeyOf(repo, encounter, path string) modelKey {
	if repo == "" {
		return modelKey{Repo: "path:" + filepath.Clean(path), Encounter: encounter}
	}
	return modelKey{Repo: filepath.Clean(repo), Encounter: encounter}
}
