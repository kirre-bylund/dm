package provision

import "path/filepath"

// Claude is the Claude Code harness. It reads the Agent Skills layout under
// ~/.claude/skills and has no extension concept, so the two skills are the
// whole install. The two extensions would need their typed tools in a form
// Claude can load, which is MCP, and that is not this adapter: the skills
// alone teach the verbs, the box and the plan, which is what a Claude session
// needs. See docs/internals/13-harnesses.md.
func Claude(home string) Harness {
	dir := filepath.Join(home, ".claude")
	return Harness{
		Name: "claude",
		Dir:  dir,
		Mounts: []Mount{
			{Kind: KindSkill, Dir: filepath.Join(dir, "skills"), Name: "dm-fleet"},
			{Kind: KindSkill, Dir: filepath.Join(dir, "skills"), Name: "dungeon"},
		},
	}
}
