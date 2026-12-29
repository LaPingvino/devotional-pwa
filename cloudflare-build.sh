#!/usr/bin/env bash
# Cloudflare Pages build script
# Installs Dolt, clones DB, generates data files, builds Hugo site
set -e

# Install Dolt binary directly (install.sh requires root; downloading binary doesn't)
mkdir -p "$HOME/bin"
export PATH="$HOME/bin:$HOME/.local/bin:$PATH"
if ! command -v dolt &>/dev/null; then
  echo "Installing Dolt..."
  curl -fsSL "https://github.com/dolthub/dolt/releases/latest/download/dolt-linux-amd64.tar.gz" \
    | tar -xz --strip-components=2 -C "$HOME/bin" dolt-linux-amd64/bin/dolt
fi
echo "Dolt version: $(dolt version)"

# Install Hugo (Cloudflare Pages has Hugo but may not be the right version)
HUGO_VERSION="${HUGO_VERSION:-0.156.0}"
if ! hugo version 2>/dev/null | grep -q "$HUGO_VERSION"; then
  echo "Installing Hugo $HUGO_VERSION..."
  curl -fsSL "https://github.com/gohugoio/hugo/releases/download/v${HUGO_VERSION}/hugo_extended_${HUGO_VERSION}_linux-amd64.tar.gz" \
    | tar -xz -C "$HOME/bin" hugo
fi
echo "Hugo version: $(hugo version)"

# Clone the prayer database (public DoltHub repo, no auth needed)
if [ -d "bahaiwritings/.dolt" ]; then
  echo "Pulling latest bahaiwritings..."
  (cd bahaiwritings && dolt pull origin main) || {
    echo "Pull failed — doing fresh clone..."
    rm -rf bahaiwritings
    dolt clone holywritings/bahaiwritings
  }
else
  echo "Cloning bahaiwritings (this takes ~2 minutes)..."
  dolt clone holywritings/bahaiwritings
fi

# Generate Hugo data files from Dolt
echo "Generating data files..."
go run scripts/gen_hugo_data.go --dolt-dir ./bahaiwritings --out-dir .

# Generate Library catalog from Dolt
echo "Generating library catalog..."
go run scripts/gen_library_data.go --dolt-dir ./bahaiwritings --out-dir .

# Copy Bible and Quran JSON to static/data for client-side fetch
mkdir -p static/data/bible static/data/quran
cp assets/bible/*.json static/data/bible/ 2>/dev/null || true
cp assets/quran/*.json static/data/quran/ 2>/dev/null || true
echo "Bible/Quran data: $(ls static/data/bible/*.json 2>/dev/null | wc -l) bible, $(ls static/data/quran/*.json 2>/dev/null | wc -l) quran"

# Type-check the shared JS modules (tsgo over checkJs; see tsconfig.json).
# Catches undefined names / typo'd members / bad calls in static/js/ before
# they ship. Inline layout scripts are not covered — keep shared logic in
# static/js/ partly for this reason.
echo "Type-checking static/js (tsgo)..."
npx -y @typescript/native-preview --noEmit

# Generate i18n bundle
echo "Generating i18n bundle..."
go run scripts/gen_i18n.go --dolt-dir ./bahaiwritings

# Prayer books are made with InQuire (scripts/gen_prayer_books.go),
# which needs Go >= 1.26. PRAYER_BOOKS=old falls back to the gofpdf
# generator (scripts/gen_pdf.go, kept for one release) with its
# fonttools subsetting.
if [ "$PRAYER_BOOKS" = "old" ]; then
  pip install fonttools 2>/dev/null || pip3 install fonttools 2>/dev/null || true
  echo "fonttools: $(pyftsubset --version 2>&1 || echo 'not available (PDFs will use full fonts)')"
else
  go_version=$(go version | sed -E 's/.*go([0-9]+\.[0-9]+).*/\1/')
  case "$go_version" in
    1.2[6-9]*|1.[3-9][0-9]*|[2-9].*) ;;
    *)
      echo "Go $go_version is too old for InQuire (needs >= 1.26); installing..."
      curl -fsSL https://go.dev/dl/go1.26.0.linux-amd64.tar.gz -o /tmp/go.tar.gz
      mkdir -p "$HOME/go-sdk" && tar -C "$HOME/go-sdk" -xzf /tmp/go.tar.gz
      export PATH="$HOME/go-sdk/go/bin:$PATH"
      go version
      ;;
  esac
fi

# Download additional Noto fonts for non-Latin scripts (CJK, Indic, SE Asian, etc.)
# These are too large to keep in the repo but essential for the Asian/Other PDF.
NOTO_BASE="https://github.com/notofonts/notofonts.github.io/raw/main/fonts"
mkdir -p fonts
download_font() {
  local file="$1" url="$2"
  [ -f "fonts/$file" ] && return
  echo "  Downloading $file..."
  curl -fsSL "$url" -o "fonts/$file" || echo "  Warning: failed to download $file (skipping)"
}
# CJK: variable TTF uses TrueType (glyf) outlines, unlike the static OTF (CFF)
# gofpdf only supports TrueType outlines, so we use the variable TTF here.
# pyftsubset creates a subset; gofpdf uses the glyf table and ignores gvar.
download_font "NotoSerif-Bold.ttf" \
  "https://github.com/googlefonts/noto-fonts/raw/main/hinted/ttf/NotoSerif/NotoSerif-Bold.ttf"
download_font "NotoSerif-Italic.ttf" \
  "https://github.com/googlefonts/noto-fonts/raw/main/hinted/ttf/NotoSerif/NotoSerif-Italic.ttf"
download_font "NotoSerif-BoldItalic.ttf" \
  "https://github.com/googlefonts/noto-fonts/raw/main/hinted/ttf/NotoSerif/NotoSerif-BoldItalic.ttf"
download_font "NotoSerifCJKsc-VF.ttf" \
  "https://github.com/googlefonts/noto-cjk/raw/main/Serif/Variable/TTF/NotoSerifCJKsc-VF.ttf"
# Indic scripts
download_font "NotoSerifDevanagari-Regular.ttf" \
  "$NOTO_BASE/NotoSerifDevanagari/full/ttf/NotoSerifDevanagari-Regular.ttf"
download_font "NotoSerifBengali-Regular.ttf" \
  "$NOTO_BASE/NotoSerifBengali/full/ttf/NotoSerifBengali-Regular.ttf"
download_font "NotoSerifTamil-Regular.ttf" \
  "$NOTO_BASE/NotoSerifTamil/full/ttf/NotoSerifTamil-Regular.ttf"
download_font "NotoSerifTelugu-Regular.ttf" \
  "$NOTO_BASE/NotoSerifTelugu/full/ttf/NotoSerifTelugu-Regular.ttf"
download_font "NotoSerifMalayalam-Regular.ttf" \
  "$NOTO_BASE/NotoSerifMalayalam/full/ttf/NotoSerifMalayalam-Regular.ttf"
download_font "NotoSerifKannada-Regular.ttf" \
  "$NOTO_BASE/NotoSerifKannada/full/ttf/NotoSerifKannada-Regular.ttf"
download_font "NotoSerifGujarati-Regular.ttf" \
  "$NOTO_BASE/NotoSerifGujarati/full/ttf/NotoSerifGujarati-Regular.ttf"
download_font "NotoSerifGurmukhi-Regular.ttf" \
  "$NOTO_BASE/NotoSerifGurmukhi/full/ttf/NotoSerifGurmukhi-Regular.ttf"
# Southeast Asian
download_font "NotoSerifThai-Regular.ttf" \
  "$NOTO_BASE/NotoSerifThai/full/ttf/NotoSerifThai-Regular.ttf"
download_font "NotoSerifLao-Regular.ttf" \
  "$NOTO_BASE/NotoSerifLao/full/ttf/NotoSerifLao-Regular.ttf"
download_font "NotoSerifKhmer-Regular.ttf" \
  "$NOTO_BASE/NotoSerifKhmer/full/ttf/NotoSerifKhmer-Regular.ttf"
# Other
download_font "NotoSerifHebrew-Regular.ttf" \
  "$NOTO_BASE/NotoSerifHebrew/full/ttf/NotoSerifHebrew-Regular.ttf"
download_font "NotoSerifEthiopic-Regular.ttf" \
  "$NOTO_BASE/NotoSerifEthiopic/full/ttf/NotoSerifEthiopic-Regular.ttf"
download_font "NotoSerifArmenian-Regular.ttf" \
  "$NOTO_BASE/NotoSerifArmenian/full/ttf/NotoSerifArmenian-Regular.ttf"
download_font "NotoSerifOriya-Regular.ttf" \
  "$NOTO_BASE/NotoSerifOriya/full/ttf/NotoSerifOriya-Regular.ttf"
download_font "NotoSerifSinhala-Regular.ttf" \
  "$NOTO_BASE/NotoSerifSinhala/full/ttf/NotoSerifSinhala-Regular.ttf"
download_font "NotoSerifTibetan-Regular.ttf" \
  "$NOTO_BASE/NotoSerifTibetan/full/ttf/NotoSerifTibetan-Regular.ttf"
download_font "NotoSerifMyanmar-Regular.ttf" \
  "$NOTO_BASE/NotoSerifMyanmar/full/ttf/NotoSerifMyanmar-Regular.ttf"
download_font "NotoSansThaana-Regular.ttf" \
  "$NOTO_BASE/NotoSansThaana/full/ttf/NotoSansThaana-Regular.ttf"
echo "Fonts in fonts/: $(ls fonts/*.ttf fonts/*.otf 2>/dev/null | wc -l) files"
# InQuire finds fonts through the system/user font dirs, not ./fonts:
# install the same set there (NotoSerif + NotoNaskhArabic from the repo,
# the downloaded script fonts above). A failed download above already
# warned; here a missing font dir is loud.
mkdir -p "$HOME/.local/share/fonts"
cp fonts/*.ttf fonts/*.otf "$HOME/.local/share/fonts/" 2>/dev/null || true
ls "$HOME/.local/share/fonts/" | wc -l

# Generate prayer books: per-language, combined volumes, Short
# Obligatory Prayer. Filenames are the contract the prayer pages link.
# InQuire route keeps each book's .dj source build-internal in prayer-book-src/.
echo "Generating prayer book PDFs and EPUBs..."
mkdir -p static/downloads
if [ "$PRAYER_BOOKS" = "old" ]; then
  go run scripts/gen_pdf.go --db ./bahaiwritings --lang all --both \
    --font-dir ./fonts --out-dir ./static/downloads --phelps-base-url /phelps/
  go run scripts/gen_pdf.go --db ./bahaiwritings --lang all --combined --both \
    --font-dir ./fonts --out-dir ./static/downloads --phelps-base-url /phelps/
  go run scripts/gen_pdf.go --db ./bahaiwritings --phelps-only BH11209 --both \
    --font-dir ./fonts --out-dir ./static/downloads --phelps-base-url /phelps/
else
  go run scripts/gen_prayer_books.go --db ./bahaiwritings --lang all \
    --out-dir ./static/downloads --src-dir ./prayer-book-src
  # Combined volume via InQuire: the fully merged all-languages book,
  # PDF (streamed, stored split into parts under the 25 MiB file cap,
  # recombined in the browser) plus EPUB.
  go run scripts/gen_prayer_books.go --db ./bahaiwritings --lang all --combined \
    --out-dir ./static/downloads --src-dir ./prayer-book-src
  go run scripts/gen_prayer_books.go --db ./bahaiwritings --phelps-only BH11209 \
    --out-dir ./static/downloads --src-dir ./prayer-book-src
fi

echo "PDF/EPUB generation complete: $(ls static/downloads/*.pdf 2>/dev/null | wc -l) PDFs"

# Prayer-book picker renderer: InQuire compiled to WebAssembly from
# the pinned module (scripts/pickerwasm + scripts/bookgen), stored
# gzip-compressed under the 25 MiB per-file cap and served with
# Content-Encoding: gzip (static/_headers). Lazy-loaded by the
# picker page only; the service worker caches it after first use.
echo "Building picker wasm..."
mkdir -p static/picker
GOOS=js GOARCH=wasm go build -trimpath -ldflags="-s -w" \
  -o static/picker/inquire.wasm ./scripts/pickerwasm
gzip -9 -f static/picker/inquire.wasm
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" static/picker/wasm_exec.js
echo "Picker wasm: $(ls -la static/picker/ | awk 'NR>1 {print $9, $5}')"

# Faces the picker fetches on demand per script (Noto, OFL 1.1).
# CJK is deliberately absent: its variable face is too large to
# serve per download, so picker PDF names that script as uncovered
# (EPUB and the ready-made downloads cover it).
mkdir -p static/fonts/picker
for f in NotoSerif-Regular.ttf NotoSerif-Bold.ttf NotoSerif-Italic.ttf \
         NotoSerif-BoldItalic.ttf NotoNaskhArabic-Regular.ttf \
         NotoSerifDevanagari-Regular.ttf NotoSerifBengali-Regular.ttf \
         NotoSerifTamil-Regular.ttf NotoSerifTelugu-Regular.ttf \
         NotoSerifMalayalam-Regular.ttf NotoSerifKannada-Regular.ttf \
         NotoSerifGujarati-Regular.ttf NotoSerifGurmukhi-Regular.ttf \
         NotoSerifHebrew-Regular.ttf NotoSerifEthiopic-Regular.ttf \
         NotoSerifArmenian-Regular.ttf NotoSerifThai-Regular.ttf \
         NotoSerifLao-Regular.ttf NotoSerifKhmer-Regular.ttf \
         NotoSerifSinhala-Regular.ttf NotoSerifOriya-Regular.ttf \
         NotoSerifTibetan-Regular.ttf NotoSerifMyanmar-Regular.ttf \
         NotoSansThaana-Regular.ttf; do
  cp "fonts/$f" "static/fonts/picker/$f" 2>/dev/null \
    || echo "  Warning: picker face $f missing (picker PDF will name its script)"
done
echo "Picker faces: $(ls static/fonts/picker/ | wc -l) files"

# Build Hugo site
echo "Building Hugo site..."
hugo --minify

# Legacy iOS 9 / Safari 9 ES5 transpile + AppCache stamp
if [ -f public/legacy.appcache ]; then
  STAMP="$(git rev-parse --short HEAD 2>/dev/null || date -u +%Y%m%d%H%M%S)"
  sed -i "s/^# build-stamp:.*/# build-stamp: ${STAMP}/" public/legacy.appcache
fi
ES5_TOOLS_DIR="${ES5_TOOLS_DIR:-/tmp/es5-tools}"
if [ ! -d "$ES5_TOOLS_DIR/node_modules/@swc/core" ] || [ ! -d "$ES5_TOOLS_DIR/node_modules/acorn" ]; then
  echo "Installing @swc/core and acorn into $ES5_TOOLS_DIR for ES5 transpilation..."
  mkdir -p "$ES5_TOOLS_DIR"
  npm --prefix "$ES5_TOOLS_DIR" install --no-audit --no-fund @swc/core acorn
fi
echo "Transpiling site JS to ES5 for legacy Safari/iOS 9..."
ES5_TOOLS_DIR="$ES5_TOOLS_DIR" node scripts/transpile-es5.mjs public

