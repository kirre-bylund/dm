# Plan

`dm plan` splits one task into units, runs one worker agent per unit, and lands
the result. Read this page to write a plan, dispatch it, watch the graph and
merge what it proved.

A unit is one reviewable change. It names the worker agent, the paths that agent
may touch, and one command that proves the work. Units order themselves with
`deps`, so independent work runs at once.

You write the plan and read the graph. The worker agent in the pane writes the
unit. You never open a source file to make a unit pass.

## The plan file

A plan is one file, `.dungeon/plan.yaml`, beside the work it describes. It stays
in git, so the split and the proof review like any other diff.

```sh
dm plan init     # write a starter .dungeon/plan.yaml
dm plan check    # refuse a plan that cannot dispatch
```

`dm plan init` also writes `.dungeon/.gitignore`, which keeps the run out of
git.

A plan names its branch prefix, its base branch, its sidebar group and its
concurrency. Then it names the agents and the units:

```yaml
encounter: auth-timeouts     # the branch prefix for every worktree
repo: /abs/path/to/repo
base: main
project: auth                # the sidebar group; defaults to the folder name
concurrency: 2

minions:
  - {id: w1, role: worker, worktree: w1}    # writes, in its own worktree
  - {id: r1, role: reviewer, of: w1}        # reads w1 and returns a verdict

units:
  - id: api-timeout
    minion: w1
    paths: [apps/api/**]              # every file this unit may touch
    goal: Make the read timeout injectable.
    accept: go test ./apps/api/...    # exit 0 is the only proof
  - id: review-api
    minion: r1
    deps: [api-timeout]
    verdict: "Verdict: PASS"          # this report line proves the unit
```

`paths` is also the commit guard. A unit whose changed files leave its paths is
refused, and the note names the field to widen.

A unit with no `accept` and no `verdict` settles `unproven`. Nothing that
depends on it starts.

## The loop

| step | command | what happens |
| --- | --- | --- |
| write | `dm plan init` | a starter plan and its `.gitignore` |
| check | `dm plan check` | findings, or a clean plan |
| dispatch | `dm plan up` | a workspace and one pane per agent, then the first units start |
| round | `dm plan next` | it reads the units that stopped and dispatches the ready ones |
| watch | `dm plan view` | the live graph, in a pane beside the work |
| watch all | `dm plan fleet` | every encounter in one pane, with the selected lane's live output |
| land | `dm plan land` | it merges the done units, then re-runs every accept on the result |
| stop | `dm plan down` | it closes the workspace and keeps the run |
| read live | `dm web` | the fleet, one encounter and one unit as pages, refreshed |
| read after | `dm plan export` | one HTML page of the plan, the run and the files it left |

Run `dm plan next` until it says nothing to do. It is safe to run again.

`dm plan view` opens on the graph. Press `d` for one unit, `space` for the
actions, and `space f` to jump to that unit's pane.

`dm plan fleet` shows every encounter under the nearest `.dungeon` in one
pane. Add `--all` and it gathers every plan in the session, across repos: it
reads the repository of every pane, so a lane worktree in another checkout
folds into the plan it copies, and it hides a plan with no unit working,
blocked, ready or failed. A session it cannot read shows no plans, never the
working directory's.

`dm plan clear` retires a plan whose units are all done. Add `--remove` to
take its briefs and reports with it.

`dm plan <verb> --help` prints every flag for that verb. `dm man` carries the
whole set.

## Briefs and reports

`dm plan up` writes one brief per unit to `.dungeon/briefs/<unit>.md`. The
worker agent starts with that file and nothing else.

The brief names the paths the unit owns, the accept command, the report path and
the reports of its deps.

The worker agent writes `.dungeon/reports/<unit>.md` when it stops. It also
posts one entry to the session message log, under `lane/<plan>/<worker>`. The
report is the record. The entry is only a wake-up.

`dm plan next` runs the accept command in the unit's worktree and settles the
unit on the report and on that command. A done entry in the log is not a
verdict.

## Reading the plan in a browser

`dm web` serves the plan beside the session page, under the same token. The
addresses are one per level of the record:

| route | what it answers |
| --- | --- |
| `/plan/` | the fleet: one row per unit, band by band |
| `/plan/<project>/<encounter>/` | one encounter: its units by status, one line each |
| `/plan/<project>/<encounter>/<unit>/` | one unit: report, brief, history, files |

`<project>` is the plan's `project`, else the checkout's folder name. The fleet
and the encounter pages poll, so a status moves as `dm plan next` writes it. A
unit page is a record: it loads once and holds still, so a reader can select
the text.

A unit page links its lane's pane, so a page and the transcript behind it are
one tap apart. That link is why the viewer lives on the session page: it has
nothing to link to on its own.

An encounter page draws two views, and the header switches between them. `list`
is the table the terminal draws. `graph` is the plan as arrows, read downwards:
one row per wave of work, one node per unit, and an edge from the unit that must
finish down to the one that waits. A dashed rule separates the waves. It is what
`dm plan view` shows as indented rows, drawn as a shape, and it polls, so a unit
changes colour as it moves.

Downwards because that is how the work went and how a page scrolls: depth is the
tall axis, so the busiest wave decides the width rather than the deepest chain.
A sixty unit plan across twelve waves is twelve rows deep and five units wide,
which reads on a phone as well as on a desk. A dep that points into another plan
has no node to point at, so the graph names it below the drawing.

The drawing comes in two sizes, and the size follows the plan. Up to thirty units
it draws roomy, with the lane in each box. Past that it draws dense, without the
lane, and truncates the id. Either way it fills the page up to one and a half
times its own width, and a drawing wider than the page keeps its size and
scrolls, because a 2,400 unit wide graph fitted to a window is text nobody can
read.

Inside a wave the work that wants a person stands first: blocked, then failed,
then working, then ready, then settled. A caption under the drawing says how many
units, deps and waves it holds.

One writer per encounter: a round holds the state in memory, so `next`, `up`,
`land`, `down`, `set`, `link`, `attach` and `clear` take the encounter's lock
first. A second run refuses at once and names the run that holds it. Reading
never waits.

The fleet scans the checkouts the session's panes work in, which is the rule
`dm plan fleet --all` uses. One scan answers every reader for two seconds, so
four open tabs cost one worktrunk call.

## The record

An encounter leaves a directory: the plan, the state, one brief and one report
per unit, and whatever `dm plan attach` kept beside a unit.

`dm plan export` turns that directory into one HTML page. The page carries the
units in status order, the history of each, and the briefs and reports as prose.
It asks for nothing: no stylesheet, no font, no script, so it opens from a
folder, from a laptop offline, and after the checkout is gone. Send it to
somebody who was not there; the live pages are for you.

```sh
dm plan export                 # .dungeon/export.html, beside the state
dm plan export -o report.html  # anywhere
dm plan export -o -            # the page on stdout
dm plan export --open          # write it, then open it
```

The page reads the record, not the session: a finished encounter has no live
agent to name. `dm plan clear` deletes the plan and keeps the state, the
briefs and the reports, so the page outlives the plan it renders.

## The commit rule

A worker agent leaves uncommitted changes in its worktree and writes its
report. The tool commits that worktree on the worker agent's branch when the
unit stops.

Read a report for three things: what changed, what it ran, and what it did not
do. A report that claims a test passed without its command and exit code states
a claim.

## The old name

`dungeon <verb>` is the old name for `dm plan <verb>`. The two spellings run
the same command, and the plan file keeps its `.dungeon/` folder.

## Where the rest is

- [Message log](message-log.md) explains the `lane/<plan>/<worker>` key.
- [Status](status.md) explains the state a worker agent reports.
- [Scripting](scripting.md) explains `dm exec`, for a script that drives a pane.
- `skills/dm-fleet/SKILL.md` carries the judgement a schema cannot.
