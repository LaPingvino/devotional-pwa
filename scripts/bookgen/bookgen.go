// Package bookgen renders a prayer book (.dj source) to PDF or EPUB
// with InQuire, in a browser (js/wasm) or natively: the picker
// counterpart of scripts/gen_prayer_books.go's renderBook, same
// bundle/epub/render calls, same cover. InQuire core is now
// font-free (cbe718fd): the host registers its faces, per family and
// per script (typeset.RegisterHostFonts + FaceForScript), because in
// the browser there are no system fonts to fall back on.
package bookgen

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"sync"

	"github.com/LaPingvino/inquire/bundle"
	"github.com/LaPingvino/inquire/epub"
	"github.com/LaPingvino/inquire/render"
	"github.com/LaPingvino/inquire/typeset"
)

// fonts: family (lowercase) -> style key ("", "b", "i", "bi") -> bytes.
// scriptFonts: ISO 15924 script code ("Arab", "Deva", ...) -> bytes.
var (
	mu          sync.Mutex
	fonts       = map[string]map[string][]byte{}
	scriptFonts = map[string][]byte{}
)

// RegisterFont gives the renderer one face. style is "", "bold",
// "italic" or "bolditalic". Missing styles fall back to regular.
func RegisterFont(family, style string, data []byte) {
	mu.Lock()
	defer mu.Unlock()
	fam := strings.ToLower(family)
	if fonts[fam] == nil {
		fonts[fam] = map[string][]byte{}
	}
	key := ""
	if strings.Contains(style, "bold") {
		key += "b"
	}
	if strings.Contains(style, "italic") {
		key += "i"
	}
	fonts[fam][key] = data
	registerHostLocked()
}

// RegisterScriptFont gives the renderer the face for one script
// (FaceForScript): Arabic text prints in Naskh even inside a book
// whose text face is Noto Serif.
func RegisterScriptFont(script string, data []byte) {
	mu.Lock()
	defer mu.Unlock()
	scriptFonts[script] = data
	registerHostLocked()
}

func faceLocked(family string, bold, italic bool) []byte {
	styles := fonts[strings.ToLower(family)]
	if styles == nil {
		return nil
	}
	key := ""
	if bold {
		key += "b"
	}
	if italic {
		key += "i"
	}
	if d := styles[key]; d != nil {
		return d
	}
	if d := styles[""]; d != nil {
		return d
	}
	for _, d := range styles {
		return d
	}
	return nil
}

// registerHostLocked (re)registers the registry with InQuire. The
// text face is "Noto Serif" regular when present, else any regular.
func registerHostLocked() {
	regular := faceLocked("Noto Serif", false, false)
	if regular == nil {
		for fam := range fonts {
			if regular = faceLocked(fam, false, false); regular != nil {
				break
			}
		}
	}
	typeset.RegisterHostFonts(typeset.PDFFonts{
		Regular:    regular,
		Bold:       faceLocked("Noto Serif", true, false),
		Italic:     faceLocked("Noto Serif", false, true),
		BoldItalic: faceLocked("Noto Serif", true, true),
		Family: func(name string, bold, italic bool) []byte {
			mu.Lock()
			defer mu.Unlock()
			return faceLocked(name, bold, italic)
		},
		Face: func(name string, weight int, italic bool) (typeset.FaceFound, bool) {
			mu.Lock()
			defer mu.Unlock()
			d := faceLocked(name, weight >= 600, italic)
			if d == nil {
				return typeset.FaceFound{}, false
			}
			return typeset.FaceFound{Data: d, Family: name, Weight: weight, Italic: italic}, true
		},
		FaceForScript: func(script, lang string, weight int, italic bool) (typeset.FaceFound, bool) {
			mu.Lock()
			defer mu.Unlock()
			d := scriptFonts[script]
			if d == nil {
				return typeset.FaceFound{}, false
			}
			return typeset.FaceFound{Data: d}, true
		},
	})
}

// Result is one rendered book.
type Result struct {
	Bytes []byte
	Pages int // PDF only
}

// Render renders dj source to "pdf" or "epub" with a generated raster
// cover (title/subtitle/lang for the cover; identifier for the EPUB).
func Render(dj, format, title, subtitle, lang, identifier string) (Result, error) {
	b, err := bundle.Parse(dj)
	if err != nil {
		return Result{}, fmt.Errorf("parse .dj: %w", err)
	}
	cover, err := coverPNG(title, subtitle, lang)
	if err != nil {
		return Result{}, fmt.Errorf("cover: %w", err)
	}
	if b.Files == nil {
		b.Files = map[string][]byte{}
	}
	b.Files["assets/cover.png"] = cover

	var buf bytes.Buffer
	switch format {
	case "epub":
		if err := epub.Write(b, &buf, epub.Options{Identifier: identifier}); err != nil {
			return Result{}, fmt.Errorf("epub: %w", err)
		}
		return Result{Bytes: buf.Bytes()}, nil
	case "pdf":
		res, err := render.PDF(b, &buf, render.Options{Final: true})
		if err != nil {
			return Result{}, fmt.Errorf("pdf: %w", err)
		}
		return Result{Bytes: buf.Bytes(), Pages: len(res.Drawing.Pages)}, nil
	default:
		return Result{}, fmt.Errorf("unknown format %q", format)
	}
}

// coverPNG is gen_prayer_books.go's cover, parameterised: nine-pointed
// star in orange on deep blue (blue/orange, never red/green), title
// typeset by InQuire over it. Raster always (Kindle contract).
func coverPNG(title, subtitle, lang string) ([]byte, error) {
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
	titleDJ := "+++\n[meta]\ntitle = \"cover\"\nlang = \"" + lang + "\"\npaper = \"a4\"\n" + `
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
` + escapeDjot(title) + "\n"
	if subtitle != "" {
		titleDJ += "\n{.CoverSub}\n" + escapeDjot(subtitle) + "\n"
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
	page := render.Image(res, 1, float64(W)/595.28)
	pb := page.Bounds()
	for y := 0; y < H && y < pb.Dy(); y++ {
		for x := 0; x < W && x < pb.Dx(); x++ {
			r, _, _, _ := page.At(pb.Min.X+x, pb.Min.Y+y).RGBA()
			dark := 255 - int(r>>8)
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

var djotEscaper = strings.NewReplacer(
	`\`, `\\`, `{`, `\{`, `}`, `\}`, `[`, `\[`, `]`, `\]`,
	`*`, `\*`, `_`, `\_`, "`", "\\`", `#`, `\#`,
)

func escapeDjot(s string) string { return djotEscaper.Replace(s) }
