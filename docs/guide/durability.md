# Durability

dm keeps a session alive after your client quits, after the server dies and
after a reboot. Read this page to know what each event keeps and which file
holds the rest.

## What a detach keeps

`d` or `q` detaches. The panes, their processes and their scrollback stay, and
`dm attach -s work` draws the screen as you left it. A detach costs nothing and
takes no preparation.

## What a restart keeps

`dm restart -s work`, or `R` after the prefix, stops the server in order and
starts the one that follows. It needs no detach. An attached client re-execs the
binary on disk and reconnects, so both sides of the socket run the new build.
Every pane keeps its daemon, its screen and its scrollback. That is how an
upgrade reaches a live session.

| event | server | pane processes | screen and scrollback | layout and names |
| --- | --- | --- | --- | --- |
| `d` or `q` | keeps running | keep running | kept | kept |
| `dm restart -s work` or `R` | replaced | keep running | kept | kept |
| `dm kill -s work` | stops | keep running | kept | kept |
| `kill -9` on the server | dies | keep running | kept | kept |
| reboot | starts on the next call | new processes | lost | restored from `state.json` |
| `dm reset -s work --force` | stops | reaped | lost | lost |

## When the server dies

Kill the server with `kill -9`, a crash or a logout, and the panes keep running,
including their shells. Each pane daemon has its own unix socket and starts in
its own session with `setsid`. It outlives the server that spawned it.

The next CLI call or attach starts the server. The server reads `state.json`
and adopts the live pane daemons instead of respawning them. The server removes a
pane whose shell or argv program exits, and its split collapses. Focus moves to
a live neighbour.

`dm restart` handles a server that does not answer its restart action. It stops
the server the way `dm kill` does and starts the next one. The panes survive
either path.

## After a reboot

A reboot ends the pane processes. The layout, focus, window names, cwd and
each pane's argv are in `state.json`. The server spawns fresh shells, or the
recorded argv program, in the same places.

The screen and scrollback are gone with the processes. The message log, the
asks, the forms and the secrets registry come back, because `state.json` carries
them too.

The server marks a respawned pane `restart: true` in the snapshot. The mark
separates a pane the server respawned from one it adopted with its screen
intact. `dm list --json` carries it.

## The pane daemon

The server removes a pane's socket when it drops the pane. A daemon that
outlived that removal would be unreachable, and its shell would leak. So the
daemon watches its own socket path. When the path is gone, or names a different
file, it stops its shell and exits.

The check is why a pane daemon survives a server restart but not a pane close.
A missing client is normal during a restart, and a missing socket path is final.

## The memory ceiling

A pane daemon runs with a memory ceiling 32 MiB above its scrollback budget. A
larger scrollback raises the ceiling by the same amount.

## The state tree

| the variable | the root |
| --- | --- |
| `$DM_STATE` | that directory |
| else `$XDG_STATE_HOME` | `$XDG_STATE_HOME/dm` |
| else | `~/.local/state/dm` |

```text
<root>/prefs.json                          the client's own preferences
<root>/sessions/<name>/state.json          layout, focus, names, cwd, the message log
<root>/sessions/<name>/web.token           the token dm web serves
<root>/sessions/<name>/webpush.json        the phone push subscriptions
<root>/sessions/<name>/webpush.key         the VAPID key pair that signs them
<root>/sessions/<name>/uploads/            pictures the web page uploaded
<root>/sessions/<name>/server.sock         RPC and client socket
<root>/sessions/<name>/server.lock         the flock that keeps one server per session
<root>/sessions/<name>/server.pid          the server process id
<root>/sessions/<name>/server.log          server stderr
<root>/sessions/<name>/panes/<id>.sock     one per pane
<root>/sessions/<name>/panes/<id>.log      pane daemon stderr
<root>/sessions/<name>/panes/<id>.sock.pid the pane process id
```

`state.json` is the file a restart reads. The server writes `server.sock`,
`server.lock`, `server.pid` and `server.log` on every start. A pane daemon writes
its own socket, log and pid file.

`dm purge` removes a dead session whose server and panes are gone. It leaves a
live session alone. It prints a `skip <name>:` line when a process or a lock
still holds a dead one. It exits 0. `dm reset -s work --force` discards a live
one.

## The upgrade path

A running session keeps the old binary until it restarts. `dm upgrade` installs
the latest release over the binary you ran, after it checks the tarball's
sha256. `dm upgrade --check` only reports. Set `DM_NO_UPDATE_CHECK=1` to stop
the check, which also stays quiet on CI and in a build with no version string.

The restart lands the upgrade on a live session. Press `R` after the prefix, or
run `dm restart -s work`. The server and every attached client start again from
the binary on disk, and every pane keeps running.

## Where the rest is

- [Sessions](sessions.md) explains detach, reattach and what a session is.
- [Panes](panes.md) explains what a pane runs.
- [Web](web.md) explains `web.token` and the two push files.
- [Scripting](scripting.md) explains `dm list --json` and the actions.
- `dm man` carries `dm restart`, `dm kill`, `dm purge`, `dm reset` and
  `dm upgrade`. `dm llms` carries the same surface.
