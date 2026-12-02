# Install

dm ships as one binary per platform, built by a release. Read this page to
install a release with the script, to install one by hand, and to know what dm
checks once it is on disk.

## Platforms

dm targets Linux and macOS only. Each ships on amd64 and arm64, which is four
tarballs per release and no other file:

| tarball | platform |
| --- | --- |
| `dm_linux_amd64.tar.gz` | Linux, x86-64 |
| `dm_linux_arm64.tar.gz` | Linux, arm64 |
| `dm_darwin_amd64.tar.gz` | macOS, Intel |
| `dm_darwin_arm64.tar.gz` | macOS, Apple silicon |

There is no Windows build, no other architecture, and no 32-bit build. The
script refuses a machine outside this list before it downloads anything, and
`dm upgrade` carries the same list.

## The script

A release publishes its own copy of this script, so a machine without a
checkout runs the same code. One line installs the latest release:

```sh
curl -fsSL https://github.com/ladydascalie/dm/releases/latest/download/install.sh | sh
```

Pin a version by fetching that release's copy, which is the release whose
tarballs it installs:

```sh
curl -fsSL https://github.com/ladydascalie/dm/releases/download/v0.10.0/install.sh | sh
```

The published copy carries two stamps: the tag it was cut from, and the
sha256 of that release's `checksums.txt`. It refuses a manifest whose digest
differs from the stamp, and refuses `DM_VERSION` naming another tag, so the
script and the release it reads cannot drift apart.

## From a checkout

Run the script from a dm checkout:

```sh
sh scripts/install.sh
```

One run does six things, in this order:

1. It reads `uname -s` and `uname -m` and names the tarball for the pair.
2. It downloads that tarball and the release's `checksums.txt`.
3. When the script carries a manifest stamp, it refuses a `checksums.txt`
   whose digest differs from it. Then it computes the tarball's sha256 and
   refuses a digest that differs from the line `checksums.txt` holds for it.
4. It unpacks the archive and refuses one that does not hold exactly one file,
   `dm`.
5. It writes the binary to `${DM_INSTALL_DIR:-$HOME/.local/bin}/dm`, staged
   beside the target and renamed over it, so a running dm is replaced in one
   step.
6. It runs `dm version` on the file it installed, then `dm doctor`, then
   `dm provision`.

The install stands whatever the last two report. `dm doctor` names a check that
failed and its exit status is 1. `dm provision` installs dm's kit into a harness
root, which you may not have yet; run it again from a checkout when you do. Run
the script once and it repeats both.

The script prints a warning when the install directory is not on your `PATH`.
Add it to your shell profile: `export PATH="$HOME/.local/bin:$PATH"`.

## The variables

| variable | meaning |
| --- | --- |
| `DM_INSTALL_DIR` | where `dm` lands, default `$HOME/.local/bin` |
| `DM_VERSION` | a tag to install from a checkout copy; a published `install.sh` installs its own tag |
| `DM_DIST_DIR` | a directory holding the tarball and `checksums.txt`, default a download |
| `DM_RELEASE_URL` | the release base, default `https://github.com/ladydascalie/dm/releases` |

`make dist` writes `out/dm_<goos>_<goarch>.tar.gz` and `out/checksums.txt`. Point
`DM_DIST_DIR` at `out` to install that build. This is how a change to the
release pipeline reaches a machine before a tag exists:

```sh
make dist
DM_DIST_DIR=$PWD/out DM_INSTALL_DIR=/tmp/dm sh scripts/install.sh
```

`DM_VERSION` installs a tag other than the latest one. It rewrites the download
URL to `/download/v<tag>`, so the tarball and the checksums come from that same
tag.

A published copy is stamped for one tag, so it refuses `DM_VERSION` naming
another. Fetch that release's `install.sh` instead: the stamp is what ties the
script to the manifest it verifies.

## By hand

Pick the row for your machine, download the tarball beside `checksums.txt`, and
check the digest before you unpack it:

```sh
asset=dm_linux_amd64.tar.gz
grep " $asset\$" checksums.txt | sha256sum -c -
tar -xzf "$asset"
mkdir -p "$HOME/.local/bin"
install -m 0755 dm "$HOME/.local/bin/dm"
```

On macOS, `shasum -a 256 dm_darwin_arm64.tar.gz` prints the digest; compare it
with the line in `checksums.txt` yourself. The archive holds one file, `dm`, at
its root, and nothing else.

## After the install

`dm version` prints the version, the commit and the platform it was built for,
for example `dm 0.9.0+abc1234 (linux/amd64)`. A `dev` version is a build that
carries no tag.

`dm doctor` reports the version and the platform, whether the backend answers,
whether `git` is on the `PATH`, the provision stamp of each harness, and the
optional helpers. The report is one table: the state, the check, and the
evidence.

```text
STATE    CHECK           DETAIL
ok       version         dev
ok       platform        linux/amd64
ok       backend         session main reachable
ok       git             /usr/bin/git
current  harness pi      /home/b/.pi/agent
current  harness claude  /home/b/.claude
ok       helper hunk     /home/b/.hunk/bin/hunk
absent   helper claude   not on PATH (optional)
```

It writes nothing. It exits 0 when every required check passes, 1 when one
fails, and 2 when it could not run.

`dm provision` puts dm's kit into a harness root, which is what teaches pi to
drive dm. It needs the harness directory to exist, and it copies the kit the
binary carries, so a release install needs no checkout. `--link` installs the
checkout's live edit instead, which is the dm repository's own loop. A provision that could not finish is a warning, not a failed install:
the binary is already in place, and running `dm provision` again costs nothing.

## Updating

`dm upgrade` replaces the binary on disk with the latest release, after checking
the tarball's sha256. `dm upgrade --check` only reports. A running session keeps
the old binary until you run `dm restart -s <name>`, or press `R` after the
prefix; every pane keeps running through it.

[Shipping](../internals/12-release.md) covers the release itself: the matrix,
the tarball shape and the checksum format. [Durability](durability.md) covers
what a restart keeps.
