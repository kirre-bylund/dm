package provision

import "path/filepath"

// Pi is the only harness this package installs into today, and this function
// is the whole adapter: the directories, the artefact names and the mounts.
// The plan and the link rules take a Harness and never ask which one it is.
//
// Pi loads ~/.pi/agent/extensions/*.ts by directory and discovers skill
// directories under ~/.pi/agent/skills, so an extension is a link file and
// each skill is a link directory. Pi carries two extensions side by side:
// dm-agent for the dm tools and dungeon-watch for the box read loop, and two
// skills: dm-fleet for the panes and dungeon for the plan. A harness with no
// extension concept mounts the skills alone; see docs/internals/13-harnesses.md.
func Pi(home string) Harness {
	dir := filepath.Join(home, ".pi", "agent")
	return Harness{
		Name: "pi",
		Dir:  dir,
		Mounts: []Mount{
			{
				Kind: KindExtension,
				Dir:  filepath.Join(dir, "extensions"),
				Name: "dm-agent.ts",
			},
			{
				Kind: KindExtension,
				Dir:  filepath.Join(dir, "extensions"),
				Name: "dungeon-watch.ts",
			},
			{
				Kind: KindSkill,
				Dir:  filepath.Join(dir, "skills"),
				Name: "dm-fleet",
			},
			{
				Kind: KindSkill,
				Dir:  filepath.Join(dir, "skills"),
				Name: "dungeon",
			},
		},
	}
}
