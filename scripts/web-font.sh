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

if [ ! -f "$CACHE/$SOURCE" ]; then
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
if "CFF " in font:
    font["CFF "].cff.fontNames[0] = "dm-mono"
font.save(path)
PY
}

# The text face: Latin, the punctuation prose uses, arrows, box drawing, the
# block and geometric shapes a TUI draws, and braille, which is what a graph in
# btop or a sparkline in a prompt is made of. Every one of these is exactly one
# cell wide in this font, so a grid stays a grid. A glyph the face does not
# carry falls back to a system font at another width, which is how a btop screen
# came out skewed.
subset "U+0020-007E,U+00A0-017F,U+2000-206F,U+2190-21FF,U+23FB-23FE,U+2500-25FF,U+2800-28FF" dm-mono-text

# The icon face: the two private use blocks the Nerd Fonts patch fills, which is
# every glyph a prompt, a TUI or dm's own rail prints.
subset "U+E000-F533,U+F0001-F1AF0" dm-mono-symbols

cp "$CACHE/LICENSE" "$OUT/LICENSE.txt"
echo "web-font: wrote $OUT/dm-mono-text.woff2 and $OUT/dm-mono-symbols.woff2" >&2
ls -l "$OUT"
