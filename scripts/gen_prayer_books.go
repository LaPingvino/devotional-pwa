// gen_prayer_books.go — prayer-book PDFs and EPUBs via InQuire.
//
// Replaces gen_pdf.go (gofpdf + hand-rolled EPUB). The data still comes
// from Dolt (source of truth; committed JSON is not read). Each book is
// first written as a .dj document (the editable source, kept under
// --src-dir), then rendered with InQuire: PDF for print, EPUB for
// e-readers. The EPUB is reflowable with a raster cover, a real
// table of contents and per-language lang/dir — the Kindle contract
// pinned by InQuire's epub/kindle_test.go.
//
// Output filenames are exactly gen_pdf.go's, so download links do not
// break: prayers_<lang>.pdf/.epub per language, prayers_all_latin.pdf,
// prayers_all_other.pdf, prayers_all.epub combined, prayers_sop.pdf/.epub
// for --phelps-only.
//
// Usage:
//
//	go run scripts/gen_prayer_books.go --db ./bahaiwritings --lang all --out-dir ./static/downloads
//	go run scripts/gen_prayer_books.go --db ./bahaiwritings --lang all --combined --out-dir ./static/downloads
//	go run scripts/gen_prayer_books.go --db ./bahaiwritings --phelps-only BH11209 --out-dir ./static/downloads
//
// Any failure is loud: the run exits non-zero and names the book.
package main

import (
	"bytes"
	"encoding/csv"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/LaPingvino/inquire/bundle"
	"github.com/LaPingvino/inquire/epub"
	"github.com/LaPingvino/inquire/render"
)

// ── Data ────────────────────────────────────────────────────────────────────

type Prayer struct {
	Phelps, Text, Name, Language, Category string
	CategoryOrder, OrderInCat              int
}

func doltCSV(dbPath, sql string) [][]string {
	cmd := exec.Command("dolt", "sql", "-q", sql, "--result-format", "csv")
	cmd.Dir = dbPath
	out, err := cmd.Output()
	if err != nil {
		fmt.Fprintf(os.Stderr, "dolt error: %v\n%s\n", err, out)
		os.Exit(1)
	}
	rows, err := csv.NewReader(bytes.NewReader(out)).ReadAll()
	if err != nil {
		fmt.Fprintf(os.Stderr, "csv error: %v\n", err)
		os.Exit(1)
	}
	if len(rows) > 0 {
		rows = rows[1:] // header
	}
	return rows
}

// queryAllPrayers fetches every prayer of every language in one query.
// The category join is deduplicated to each code's first category:
// gen_pdf.go's plain join printed a prayer once per category row it
// had (en: 452 rows for 446 prayers).
func queryAllPrayers(dbPath, source string) map[string][]Prayer {
	rows := doltCSV(dbPath, fmt.Sprintf(`
SELECT w.language, w.phelps, w.text, COALESCE(w.name,''),
       COALESCE(pbs.category_name,''),
       COALESCE(pbs.category_order,'0'),
       COALESCE(pbs.order_in_category,'0')
FROM writings w
LEFT JOIN (
    SELECT phelps_code, category_name, category_order, order_in_category,
           ROW_NUMBER() OVER (PARTITION BY phelps_code
                              ORDER BY category_order, order_in_category) AS rn
    FROM prayer_book_structure WHERE source_language = 'en:bpnet'
) pbs ON pbs.phelps_code = w.phelps AND pbs.rn = 1
WHERE w.source = '%s'
    AND w.phelps IS NOT NULL AND w.phelps <> ''
    AND (w.type IS NULL OR w.type = 'prayer')
ORDER BY w.language,
         COALESCE(pbs.category_order,9999),
         COALESCE(pbs.order_in_category,9999),
         w.phelps`, strings.ReplaceAll(source, "'", "''")))
	result := map[string][]Prayer{}
	for _, row := range rows {
		if len(row) < 7 {
			continue
		}
		var catOrd, ordInCat int
		fmt.Sscanf(row[5], "%d", &catOrd)
		fmt.Sscanf(row[6], "%d", &ordInCat)
		result[row[0]] = append(result[row[0]], Prayer{
			Language: row[0], Phelps: row[1], Text: row[2], Name: row[3],
			Category: row[4], CategoryOrder: catOrd, OrderInCat: ordInCat,
		})
	}
	return result
}

func queryTranslations(dbPath, source string) map[string][]string {
	rows := doltCSV(dbPath, fmt.Sprintf(
		"SELECT phelps, language FROM writings WHERE source='%s' AND phelps IS NOT NULL AND phelps <> '' AND (type IS NULL OR type = 'prayer') ORDER BY phelps, language",
		strings.ReplaceAll(source, "'", "''")))
	m := map[string][]string{}
	for _, row := range rows {
		if len(row) < 2 || strings.HasSuffix(row[1], "-translit") {
			continue
		}
		if !contains(m[row[0]], row[1]) {
			m[row[0]] = append(m[row[0]], row[1])
		}
	}
	return m
}

func queryLangNames(dbPath string) map[string]string {
	rows := doltCSV(dbPath, "SELECT langcode, name FROM languages WHERE inlang='en'")
	m := map[string]string{}
	for _, row := range rows {
		if len(row) >= 2 {
			m[row[0]] = row[1]
		}
	}
	return m
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// sanitizeText strips control characters and Private Use Area
// codepoints (same rule as gen_pdf.go).
func sanitizeText(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' {
			return -1
		}
		if r == 0x7F || (r >= 0x80 && r <= 0x9F) {
			return -1
		}
		if r >= 0xF000 && r <= 0xF8FF {
			return -1
		}
		return r
	}, s)
}

// ── .dj generation ──────────────────────────────────────────────────────────

var rtlLangs = map[string]bool{
	"ar": true, "fa": true, "ur": true, "he": true, "ug": true,
	"pus": true, "ckb": true, "bal": true, "brh": true,
	"tuk": true, "pan-b": true, "raj-b": true, "dv": true,
}

// nonLatinScript: the combined volumes' split, as gen_pdf.go had it
// (keeps each PDF under Cloudflare Pages' 25 MiB per-file limit).
var nonLatinScript = map[string]bool{
	"ar": true, "fa": true, "ur": true, "ug": true, "kas": true,
	"snd": true, "pus": true, "ckb": true, "bal": true, "brh": true,
	"tuk": true, "pan-b": true, "raj-b": true,
	"zh-Hans": true, "zh-Hant": true, "ja": true, "ko": true,
	"hi": true, "mr": true, "ne": true, "san": true, "mr-b": true,
	"bho-b": true, "bho-d": true, "gbm": true, "gbm-b": true,
	"raj": true, "raj-c": true, "raj-d": true,
	"unr": true, "unr-b": true, "unr-c": true,
	"gon": true, "kfy": true, "kru": true, "ory-b": true,
	"bn": true, "ben": true, "ben-b": true, "ben-c": true,
	"ta": true, "te": true, "lmn": true, "ml": true, "kn": true,
	"tcy": true, "gu": true, "dng": true, "pa": true, "pan": true,
	"si": true, "sin": true,
	"th": true, "lo": true, "km": true, "my": true,
	"he": true, "am": true, "ti": true, "hy": true,
	"ory": true, "kxu": true, "bod": true, "dv": true,
}

const bookStyles = `
[styles.paragraph.Normal]
font = "Noto Serif"
size = 11
leading = 1.55
space-after = "8pt"

[styles.paragraph.Heading1]
size = 17
space-before = "0pt"
color = "#1d4e6b"

[styles.paragraph.Heading2]
size = 14
color = "#1d4e6b"

[styles.paragraph.Meta]
based-on = "Normal"
size = 8
color = "#767676"
space-after = "2pt"
keep-with-next = true

[styles.paragraph.AlsoIn]
based-on = "Normal"
size = 8.5
italic = true
color = "#595959"

[styles.paragraph.Verse]
based-on = "Normal"
italic = true
indent-left = "0.35in"

[styles.paragraph.Note]
based-on = "Normal"
size = 9.5
italic = true
color = "#444444"

[styles.paragraph.BookTitle]
based-on = "Normal"
size = 30
bold = true
align = "center"
color = "#1d4e6b"
space-before = "140pt"
space-after = "14pt"

[styles.paragraph.BookSub]
based-on = "Normal"
size = 15
align = "center"
color = "#595959"
space-after = "10pt"

[styles.paragraph.BookCount]
based-on = "Normal"
size = 11
align = "center"
color = "#595959"
`

// escapeDjot escapes the characters djot would read as markup, so a
// prayer's text stays the prayer's text. Verified by round-trip in
// gen_prayer_books_test.go.
func escapeDjot(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\', '`', '*', '_', '[', ']', '{', '}', '~', '^', '$', '|':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// prayerBlocks turns one prayer's stored text into .dj blocks. The
// stored convention (gen_pdf.go's markdownToHTML): "# "/"## " headings,
// "* " verse lines, "! " notes, blank line between paragraphs, single
// newline a line break within a paragraph.
func prayerBlocks(text string) string {
	var out []string
	var para []string
	flush := func() {
		if len(para) > 0 {
			out = append(out, strings.Join(para, "\n"))
			para = nil
		}
	}
	for _, line := range strings.Split(sanitizeText(text), "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == "":
			flush()
		case strings.HasPrefix(t, "## "):
			flush()
			out = append(out, "### "+escapeDjot(strings.TrimPrefix(t, "## ")))
		case strings.HasPrefix(t, "# "):
			flush()
			out = append(out, "## "+escapeDjot(strings.TrimPrefix(t, "# ")))
		case strings.HasPrefix(t, "* "):
			flush()
			out = append(out, "{.Verse}\n"+escapeDjot(strings.TrimPrefix(t, "* ")))
		case strings.HasPrefix(t, "! "):
			flush()
			out = append(out, "{.Note}\n"+escapeDjot(strings.TrimPrefix(t, "! ")))
		default:
			para = append(para, escapeLineStart(escapeDjot(t)))
		}
	}
	flush()
	return strings.Join(out, "\n\n")
}

// escapeLineStart keeps a paragraph line that starts like a list item
// or a quote from becoming one.
func escapeLineStart(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '-', '+', '>':
		return "\\" + s
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i > 0 && i < len(s) && (s[i] == '.' || s[i] == ')') {
		return s[:i] + "\\" + s[i:]
	}
	return s
}

type langSection struct {
	lang, lname string
	prayers     []Prayer
}

// book is one output volume: one language, or many sections.
type book struct {
	base     string // prayers_en, prayers_all, prayers_sop, …
	title    string
	lang     string // the book's own language (dc:language)
	subtitle string
	sections []langSection
	// linkAlsoIn: "Also in" entries link to the other section's copy
	// (combined/SOP volumes); otherwise they are plain text.
	linkAlsoIn bool
}

func (bk book) prayerCount() int {
	n := 0
	for _, s := range bk.sections {
		n += len(s.prayers)
	}
	return n
}

// dj renders the book as a .dj document.
func (bk book) dj(translations map[string][]string, included map[string]bool, date string) string {
	var b strings.Builder
	b.WriteString("+++\n[meta]\n")
	fmt.Fprintf(&b, "title = %q\nauthor = \"Bahá'í Writings\"\nlang = %q\ndate = %q\npaper = \"a4\"\n",
		bk.title, bk.lang, date)
	b.WriteString(bookStyles)
	b.WriteString("+++\n\n")
	// Title page (its own EPUB chapter, before the first heading).
	fmt.Fprintf(&b, "{.BookTitle}\n%s\n\n", escapeDjot(bk.title))
	if bk.subtitle != "" {
		fmt.Fprintf(&b, "{.BookSub}\n%s\n\n", escapeDjot(bk.subtitle))
	}
	fmt.Fprintf(&b, "{.BookCount}\n%d prayers · holywritings.net\n\n", bk.prayerCount())

	seenIDs := map[string]int{}
	idOf := func(lang, phelps string) string {
		base := strings.ToLower(lang + "-" + phelps)
		seenIDs[base]++
		if seenIDs[base] > 1 {
			return fmt.Sprintf("%s-%d", base, seenIDs[base])
		}
		return base
	}
	// First pass: the id each (lang, code) will carry, so Also-in
	// links can point at it. Duplicate codes keep the first id.
	firstID := map[string]string{}
	for _, sec := range bk.sections {
		for _, p := range sec.prayers {
			key := sec.lang + "\x00" + p.Phelps
			if _, ok := firstID[key]; !ok {
				firstID[key] = idOf(sec.lang, p.Phelps)
			} else {
				idOf(sec.lang, p.Phelps)
			}
		}
	}
	seenIDs = map[string]int{}

	for _, sec := range bk.sections {
		multi := len(bk.sections) > 1
		if multi {
			name := sec.lname
			if name == "" {
				name = sec.lang
			}
			fmt.Fprintf(&b, "# %s\n\n", escapeDjot(name))
		}
		catLevel := "#"
		if multi {
			catLevel = "##"
		}
		langAttr := ""
		if sec.lang != bk.lang {
			langAttr = fmt.Sprintf(" {lang=%s}", sec.lang)
		}
		// Group by category in first-appearance order (the stored
		// category_order is all zero, so the raw order interleaves
		// categories; gen_pdf.go grouped the same way).
		type catGroup struct {
			name    string
			prayers []Prayer
		}
		var groups []catGroup
		catIdx := map[string]int{}
		for _, p := range sec.prayers {
			if idx, seen := catIdx[p.Category]; seen {
				groups[idx].prayers = append(groups[idx].prayers, p)
			} else {
				catIdx[p.Category] = len(groups)
				groups = append(groups, catGroup{p.Category, []Prayer{p}})
			}
		}
		for _, g := range groups {
			if g.name != "" {
				fmt.Fprintf(&b, "%s %s%s\n\n", catLevel, escapeDjot(g.name), langAttr)
			}
			for _, p := range g.prayers {
				id := idOf(sec.lang, p.Phelps)
				attr := "{.Meta #" + id
				if sec.lang != bk.lang {
					attr += " lang=" + sec.lang
				}
				attr += "}"
				fmt.Fprintf(&b, "%s\n%s\n\n", attr, escapeDjot(p.Phelps))
				body := prayerBlocks(p.Text)
				if sec.lang != bk.lang && body != "" {
					// The prayer's own language on its first block; the
					// rest inherit in readers that honour lang, and dir
					// follows the first block's.
					body = "{lang=" + sec.lang + "}\n" + body
				}
				b.WriteString(body)
				b.WriteString("\n\n")
				if also := alsoIn(p, sec.lang, translations, included); len(also) > 0 {
					var parts []string
					for _, l := range also {
						if bk.linkAlsoIn {
							if target, ok := firstID[l+"\x00"+p.Phelps]; ok {
								parts = append(parts, fmt.Sprintf("[%s](#%s)", l, target))
								continue
							}
						}
						parts = append(parts, l)
					}
					fmt.Fprintf(&b, "{.AlsoIn}\nAlso in: %s\n\n", strings.Join(parts, ", "))
				}
			}
		}
	}
	return b.String()
}

func alsoIn(p Prayer, lang string, translations map[string][]string, included map[string]bool) []string {
	var out []string
	for _, l := range translations[p.Phelps] {
		if l != lang && (included == nil || included[l]) {
			out = append(out, l)
		}
	}
	return out
}

// ── Cover ───────────────────────────────────────────────────────────────────

// coverPNG draws the book's cover: a nine-pointed star in orange on
// deep blue (blue/orange, never red/green), the title and subtitle set
// by InQuire over it. Raster, always: an SVG cover stops a Kindle
// converting to Enhanced Typesetting.
func coverPNG(bk book) ([]byte, error) {
	const W, H = 1600, 2560
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	bg := color.RGBA{0x1d, 0x4e, 0x6b, 0xff}
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			img.Set(x, y, bg)
		}
	}
	star := color.RGBA{0xe8, 0x8b, 0x2e, 0xff}
	cx, cy, rOut, rIn := float64(W)/2, float64(H)*0.34, float64(W)*0.30, float64(W)*0.185
	var pts [][2]float64
	for i := 0; i < 18; i++ {
		r := rOut
		if i%2 == 1 {
			r = rIn
		}
		a := -math.Pi/2 + float64(i)*math.Pi/9
		pts = append(pts, [2]float64{cx + r*math.Cos(a), cy + r*math.Sin(a)})
	}
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			if inPolygon(float64(x), float64(y), pts) {
				img.Set(x, y, star)
			}
		}
	}
	// Title text, typeset by InQuire on a transparent-ish page and
	// composited: white text on the same blue.
	titleDJ := "+++\n[meta]\ntitle = \"cover\"\nlang = \"" + bk.lang + "\"\npaper = \"a4\"\n" + `
[styles.paragraph.Normal]
font = "Noto Serif"
color = "#000000"

[styles.paragraph.CoverTitle]
based-on = "Normal"
size = 34
bold = true
align = "center"
color = "#000000"
space-before = "430pt"

[styles.paragraph.CoverSub]
based-on = "Normal"
size = 17
align = "center"
color = "#000000"
space-before = "16pt"
+++

{.CoverTitle}
` + escapeDjot(bk.title) + "\n"
	if bk.subtitle != "" {
		titleDJ += "\n{.CoverSub}\n" + escapeDjot(bk.subtitle) + "\n"
	}
	cb, err := bundle.Parse(titleDJ)
	if err != nil {
		return nil, err
	}
	var pdfBuf bytes.Buffer
	res, err := render.PDF(cb, &pdfBuf, render.Options{Final: true})
	if err != nil {
		return nil, err
	}
	page := render.Image(res, 1, float64(W)/595.28) // A4 width in points
	// Composite: the title page is black text on white; lay it over
	// the blue ground as white text, antialiased by darkness.
	pb := page.Bounds()
	for y := 0; y < H && y < pb.Dy(); y++ {
		for x := 0; x < W && x < pb.Dx(); x++ {
			r, _, _, _ := page.At(pb.Min.X+x, pb.Min.Y+y).RGBA()
			dark := 255 - int(r>>8) // 0 on white page, 255 on black text
			if dark <= 8 {
				continue
			}
			gr, gg, gb, _ := img.At(x, y).RGBA()
			blend := func(ground int) uint8 {
				return uint8(ground + (255-ground)*dark/255)
			}
			img.Set(x, y, color.RGBA{blend(int(gr >> 8)), blend(int(gg >> 8)), blend(int(gb >> 8)), 0xff})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func inPolygon(x, y float64, pts [][2]float64) bool {
	inside := false
	for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
		xi, yi := pts[i][0], pts[i][1]
		xj, yj := pts[j][0], pts[j][1]
		if (yi > y) != (yj > y) && x < (xj-xi)*(y-yi)/(yj-yi)+xi {
			inside = !inside
		}
	}
	return inside
}

// ── Rendering ───────────────────────────────────────────────────────────────

// formats: "both", "pdf" or "epub". The combined volumes render only
// the format the site links (all-languages EPUB, split PDFs): rendering
// the all-languages PDF too ran out of memory at 11,905 prayers.
func renderBook(bk book, translations map[string][]string, included map[string]bool,
	outDir, srcDir, date, formats string) error {
	dj := bk.dj(translations, included, date)
	if srcDir != "" {
		if err := os.MkdirAll(srcDir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(srcDir, bk.base+".dj"), []byte(dj), 0o644); err != nil {
			return err
		}
	}
	b, err := bundle.Parse(dj)
	if err != nil {
		return fmt.Errorf("%s: parse .dj: %w", bk.base, err)
	}
	cover, err := coverPNG(bk)
	if err != nil {
		return fmt.Errorf("%s: cover: %w", bk.base, err)
	}
	if b.Files == nil {
		b.Files = map[string][]byte{}
	}
	b.Files["assets/cover.png"] = cover

	var epubSize, pdfSize int64
	pages := 0
	if formats != "pdf" {
		epubPath := filepath.Join(outDir, bk.base+".epub")
		f, err := os.Create(epubPath)
		if err != nil {
			return err
		}
		if err := epub.Write(b, f, epub.Options{
			Identifier: "urn:holywritings:prayers:" + strings.TrimPrefix(bk.base, "prayers_"),
		}); err != nil {
			f.Close()
			return fmt.Errorf("%s: epub: %w", bk.base, err)
		}
		if err := f.Close(); err != nil {
			return err
		}
		if es, err := os.Stat(epubPath); err == nil {
			epubSize = es.Size()
		}
	}
	if formats != "epub" {
		pdfPath := filepath.Join(outDir, bk.base+".pdf")
		pf, err := os.Create(pdfPath)
		if err != nil {
			return err
		}
		res, err := render.PDF(b, pf, render.Options{Final: true})
		if err != nil {
			pf.Close()
			return fmt.Errorf("%s: pdf: %w", bk.base, err)
		}
		if err := pf.Close(); err != nil {
			return err
		}
		pages = len(res.Drawing.Pages)
		if ps, err := os.Stat(pdfPath); err == nil {
			pdfSize = ps.Size()
		}
	}
	fmt.Printf("%s: %d prayers, %d pages, pdf %d KB, epub %d KB\n",
		bk.base, bk.prayerCount(), pages, pdfSize/1024, epubSize/1024)
	return nil
}

// ── Main ────────────────────────────────────────────────────────────────────

func main() {
	db := flag.String("db", "", "Path to dolt repo")
	lang := flag.String("lang", "en", "Language code (or 'all')")
	source := flag.String("source", "bahaiprayers.net", "Prayer source")
	outDir := flag.String("out-dir", ".", "Output directory")
	srcDir := flag.String("src-dir", "", "Keep each book's .dj source here (\"\": do not keep)")
	combined := flag.Bool("combined", false, "Combined volumes: prayers_all_latin.pdf, prayers_all_other.pdf, prayers_all.epub")
	epubOnly := flag.Bool("epub-only", false, "With --combined: only prayers_all.epub (split PDFs stay on the old generator)")
	phelpsOnly := flag.String("phelps-only", "", "All-languages document for one phelps code (e.g. BH11209) -> prayers_sop")
	title := flag.String("title", "Bahá'í Prayers", "Document title")
	flag.Parse()
	if *db == "" {
		fmt.Fprintln(os.Stderr, "--db is required")
		os.Exit(2)
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	date := time.Now().UTC().Format("2006-01-02")
	names := queryLangNames(*db)
	translations := queryTranslations(*db, *source)
	fail := func(err error) {
		fmt.Fprintln(os.Stderr, "gen_prayer_books:", err)
		os.Exit(1)
	}

	if *phelpsOnly != "" {
		code := strings.ReplaceAll(*phelpsOnly, "'", "''")
		rows := doltCSV(*db, fmt.Sprintf(
			`SELECT w.language, w.phelps, w.text, COALESCE(w.name,'')
			 FROM writings w
			 WHERE w.phelps = '%s' AND w.phelps IS NOT NULL AND w.phelps <> ''
			 ORDER BY w.language,
			   CASE w.source
			     WHEN 'bahaiprayers.net' THEN 1
			     WHEN 'bahaiprayers.org' THEN 2
			     WHEN 'bahaiprayers.app' THEN 3
			     ELSE 4
			   END`, code))
		byLang := map[string][]Prayer{}
		var order []string
		for _, row := range rows {
			if len(row) < 4 {
				continue
			}
			if _, seen := byLang[row[0]]; !seen {
				order = append(order, row[0])
			}
			// One copy per language: the best source's (first row).
			if len(byLang[row[0]]) == 0 {
				byLang[row[0]] = append(byLang[row[0]], Prayer{
					Language: row[0], Phelps: row[1], Text: row[2], Name: row[3]})
			}
		}
		sort.Slice(order, func(i, j int) bool {
			ni, nj := names[order[i]], names[order[j]]
			if ni == "" {
				ni = order[i]
			}
			if nj == "" {
				nj = order[j]
			}
			return ni < nj
		})
		var sections []langSection
		for _, l := range order {
			sections = append(sections, langSection{lang: l, lname: names[l], prayers: byLang[l]})
		}
		bk := book{
			base: "prayers_sop", lang: "en",
			title: *title + " — Short Obligatory Prayer", subtitle: "All Languages",
			sections: sections,
		}
		if err := renderBook(bk, nil, nil, *outDir, *srcDir, date, "both"); err != nil {
			fail(err)
		}
		return
	}

	all := queryAllPrayers(*db, *source)
	var langs []string
	if *lang == "all" {
		for l := range all {
			if !strings.HasSuffix(l, "-translit") {
				langs = append(langs, l)
			}
		}
		sort.Strings(langs)
	} else {
		langs = []string{*lang}
	}

	if *combined {
		var allSecs, latinSecs, otherSecs []langSection
		included := map[string]bool{}
		for _, l := range langs {
			if len(all[l]) == 0 {
				continue
			}
			included[l] = true
			sec := langSection{lang: l, lname: names[l], prayers: all[l]}
			allSecs = append(allSecs, sec)
			if nonLatinScript[l] {
				otherSecs = append(otherSecs, sec)
			} else {
				latinSecs = append(latinSecs, sec)
			}
			if l == "en" { // English in both PDF volumes, as before
				otherSecs = append(otherSecs, sec)
			}
		}
		// The EPUB is one book for all languages; the PDFs split by
		// script family for the 25 MiB file limit. Each volume renders
		// only the format the site links — the filenames are the
		// contract.
		books := []book{
			{base: "prayers_all", lang: "en", title: *title, subtitle: "All Languages",
				sections: allSecs, linkAlsoIn: true},
			{base: "prayers_all_latin", lang: "en", title: *title, subtitle: "Latin & European Scripts",
				sections: latinSecs, linkAlsoIn: true},
			{base: "prayers_all_other", lang: "en", title: *title, subtitle: "Asian & Other Scripts",
				sections: otherSecs, linkAlsoIn: true},
		}
		for _, bk := range books {
			if *epubOnly && bk.base != "prayers_all" {
				continue
			}
			formats := "pdf"
			if bk.base == "prayers_all" {
				formats = "epub"
			}
			if err := renderBook(bk, translations, included, *outDir, *srcDir, date, formats); err != nil {
				fail(err)
			}
		}
		return
	}

	// Per-language books, in parallel.
	sem := make(chan struct{}, max(1, runtime.NumCPU()))
	var wg sync.WaitGroup
	errs := make(chan error, len(langs))
	for _, l := range langs {
		prayers := all[l]
		if len(prayers) == 0 {
			fmt.Printf("Skipping %s (no prayers)\n", l)
			continue
		}
		lname := names[l]
		bk := book{
			base: "prayers_" + l, lang: l, title: *title, subtitle: lname,
			sections: []langSection{{lang: l, lname: lname, prayers: prayers}},
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if err := renderBook(bk, translations, nil, *outDir, *srcDir, date, "both"); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		fail(err)
	}
}
