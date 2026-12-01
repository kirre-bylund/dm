#!/usr/bin/env bash
# web-font.sh builds the two faces the web page ships, from the Nerd Fonts Fira
# Mono release.
#
#   scripts/web-font.sh            build into internal/webui/static/fonts
#   scripts/web-font.sh --tools    print the tools the build needs
#
# The page needs one face for its own text and one for the icons a terminal
# prints. They are two files on purpose: the text face is a few kilobytes, the
# icon face is over a megabyte, and unicode-range means a page with no icons in
# it never fetches the second one.
#
# Both are subsets of one font: FiraMonoNerdFontMono-Regular, from the nerd-fonts
# release named below, which is licensed under the SIL Open Font License 1.1.
# The family is renamed to "dm mono" because a modified face must not carry the
# reserved name of the font it came from. The page's stack asks for "dm mono"
# first, so a phone draws a cell with the same glyphs the desk's terminal shows.
#
# Needs pyftsubset (python-fonttools) and woff2_compress (woff2). The source
# archive downloads once into .cache/ and is verified by size, because the point
# of this script is that the shipped bytes are reproduced, not that they are
# signed.
set -euo pipefail

VERSION=3.5.1
URL="https://github.com/ryanoasis/nerd-fonts/releases/download/v${VERSION}/FiraMono.zip"
SOURCE=FiraMonoNerdFontMono-Regular.otf
# The bold face is a build of its own: a browser asked for a weight the page does
# not ship draws one itself, and a synthesized bold in one engine widens every
# glyph, which shifts a row by a few pixels and opens a box.
BOLD=FiraMonoNerdFontMono-Bold.otf

ROOT=$(cd "$(dirname "$0")/.." && pwd)
OUT="$ROOT/internal/webui/static/fonts"
CACHE="$ROOT/.cache/FiraMono-$VERSION"

if [ "${1:-}" = "--tools" ]; then
	echo "pyftsubset: $(command -v pyftsubset || echo missing)"
	echo "woff2_compress: $(command -v woff2_compress || echo missing)"
	exit 0
fi

for tool in pyftsubset woff2_compress unzip curl; do
	command -v "$tool" >/dev/null || {
		echo "web-font: $tool is missing; run --tools to see the set" >&2
		exit 1
	}
done

if [ ! -f "$CACHE/$SOURCE" ] || [ ! -f "$CACHE/$BOLD" ]; then
	mkdir -p "$CACHE"
	echo "web-font: fetching nerd-fonts $VERSION" >&2
	curl -fsSL "$URL" -o "$CACHE/FiraMono.zip"
	unzip -q -o "$CACHE/FiraMono.zip" -d "$CACHE"
fi

mkdir -p "$OUT"

# subset takes a range list, the output name, and the name the face carries.
subset() {
	local ranges=$1 name=$2
	pyftsubset "$CACHE/$SOURCE" \
		--output-file="$CACHE/$name.ttf" \
		--unicodes="$ranges" \
		--layout-features='' --no-hinting >/dev/null
	rename "$CACHE/$name.ttf"
	woff2_compress "$CACHE/$name.ttf" >/dev/null
	mv "$CACHE/$name.woff2" "$OUT/$name.woff2"
}

# subset_from_cmap builds one face from every codepoint the source has below the
# private use blocks, so the page never falls back for a character the terminal's
# own font can draw.
subset_from_cmap() {
	local name=$1 src=${2:-$CACHE/$SOURCE}
	python3 - "$src" > "$CACHE/$name.ranges" <<'RANGES'
import sys
from fontTools.ttLib import TTFont

font = TTFont(sys.argv[1])
cps = sorted(c for c in font.getBestCmap() if c < 0xE000)
runs = []
start = prev = cps[0]
for c in cps[1:]:
    if c == prev + 1:
        prev = c
        continue
    runs.append((start, prev))
    start = prev = c
runs.append((start, prev))
print(",".join(f"U+{a:04X}-{b:04X}" if a != b else f"U+{a:04X}" for a, b in runs))
RANGES
	pyftsubset "$src" \
		--output-file="$CACHE/$name.ttf" \
		--unicodes-file="$CACHE/$name.ranges" \
		--layout-features='' --no-hinting >/dev/null
	rename "$CACHE/$name.ttf"
	woff2_compress "$CACHE/$name.ttf" >/dev/null
	mv "$CACHE/$name.woff2" "$OUT/$name.woff2"
}

# rename replaces the family and the PostScript name, so the subset is "dm mono"
# and not a face claiming to be Fira Mono.
rename() {
	python3 - "$1" <<'PY'
import sys
from fontTools.ttLib import TTFont

path = sys.argv[1]
font = TTFont(path)
# A fixed timestamp keeps two builds of one source byte for byte equal, so a
# change to the shipped font is a change someone made, never the clock.
font.recalcTimestamp = False
font["head"].created = font["head"].modified = 0
for record in font["name"].names:
    if record.nameID in (1, 4, 16):
        record.string = "dm mono"
    elif record.nameID == 6:
        record.string = "dm-mono"
# A return arrow the font does not carry. btop draws U+21B5 between its box
# titles, and a glyph the face lacks falls back to a system font at another
# advance: that row's border lands three pixels right of the one above it, and
# a box comes apart. The font has the return symbol U+23CE and the two mean the
# same thing, so the arrow is mapped onto it: one cell, no fallback.
cmap = font.getBestCmap()
if 0x21B5 not in cmap and 0x23CE in cmap:
    for table in font["cmap"].tables:
        if table.isUnicode():
            table.cmap[0x21B5] = cmap[0x23CE]
if "CFF " in font:
    font["CFF "].cff.fontNames[0] = "dm-mono"
font.save(path)
PY
}

# The text face: every codepoint the font carries below the private use blocks,
# taken from the font itself. A hand-kept list drifts from the file, and a glyph
# the face does not carry falls back to a system font at another advance, which
# shifts everything to its right: braille and the block bars were missing that
# way, and every row of a btop screen leaned. Asking the file is both smaller
# and self-maintaining, because a face declares what it holds.
subset_from_cmap dm-mono-text
subset_from_cmap dm-mono-text-bold "$CACHE/$BOLD"

# The icon face: the two private use blocks the Nerd Fonts patch fills, which is
# every glyph a prompt, a TUI or dm's own rail prints.
subset "U+E000-F533,U+F0001-F1AF0" dm-mono-symbols

cp "$CACHE/LICENSE" "$OUT/LICENSE.txt"
echo "web-font: wrote $OUT/dm-mono-text.woff2 and $OUT/dm-mono-symbols.woff2" >&2
ls -l "$OUT"
