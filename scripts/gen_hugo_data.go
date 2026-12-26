// gen_hugo_data.go — queries Dolt and writes JSON data files for Hugo build
//
// Usage:
//   go run gen_hugo_data.go [--dolt-dir ~/bahaiwritings] [--out-dir /path/to/hugo-site]
//
// Outputs (relative to out-dir):
//   data/languages.json           — [{code, name, prayer_count, rtl}, ...]
//   assets/prayers/{lang}.json    — [{phelps, text, name, category, cat_order, order_in_cat, translations}, ...]
//   assets/phelps/{base}.json     — {pin, subcodes:[{code, anchor, title, first_line, first_line_orig,
//                                     language, word_count, subjects, notes, translations:[{language,lang_name}]}]}
//   static/data/inventory.json    — [{pin, title, first_line, first_line_orig, language, word_count,
//                                     subjects, notes, prefix, translations}, ...]

package main

import (
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/lapingvino/devotional-pwa/scripts/phelpscode"
)

var (
	doltDir = flag.String("dolt-dir", filepath.Join(os.Getenv("HOME"), "bahaiwritings"), "Dolt repo path")
	outDir  = flag.String("out-dir", "/tmp/devotional-pwa", "Hugo site root (data/ written inside)")
)

// Language info
type Language struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	PrayerCount int    `json:"prayer_count"`
	RTL         bool   `json:"rtl"`
}

// LangRef is a compact language reference (no text) used in translation lists
type LangRef struct {
	Language string `json:"language"`
	LangName string `json:"lang_name"`
}

// BookRef names a prayerbook available for a language page
type BookRef struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	Count int    `json:"count,omitempty"` // total prayer entries in this book
}

// BookCat holds one prayerbook's category assignment for a prayer
type BookCat struct {
	Category   string `json:"cat"`
	CatOrder   int    `json:"cat_order,omitempty"`
	OrderInCat int    `json:"order_in_cat,omitempty"`
}

// LangFile is the top-level structure written to assets/prayers/{lang}.json
type LangFile struct {
	Prayers     []Prayer  `json:"prayers"`
	Prayerbooks []BookRef `json:"prayerbooks,omitempty"`
	// DefaultBook is the prayerbook code the page should select on first
	// load. It's resolved data-side so the template doesn't need to repeat
	// the fallback chain. Order: own-language :bpnet → en:bpnet → first book.
	DefaultBook string `json:"default_book,omitempty"`
}

// PrayerSource holds text from one source for the same prayer.
type PrayerSource struct {
	Source  string `json:"source"`
	Version string `json:"version"`
	Text    string `json:"text"`
	Notes   string `json:"notes,omitempty"`
}

// uuidToBase36 converts a canonical UUID string (36 chars with hyphens)
// to its base36 representation (~25 chars). Used for compact /p/?v=
// permalinks. Mirrors the JS implementation in static/js/uuid-base36.js.
// Returns the input unchanged if it's not a valid UUID.
func uuidToBase36(uuid string) string {
	hex := strings.ReplaceAll(uuid, "-", "")
	if len(hex) != 32 {
		return uuid
	}
	n := new(big.Int)
	if _, ok := n.SetString(hex, 16); !ok {
		return uuid
	}
	return n.Text(36)
}

// Prayer for per-language data files
type Prayer struct {
	Phelps        string `json:"phelps"`
	Text          string `json:"text"`
	Name          string `json:"name,omitempty"`
	Category      string `json:"category,omitempty"`
	CategoryOrder int    `json:"cat_order,omitempty"`
	OrderInCat    int    `json:"order_in_cat,omitempty"`
	Source        string `json:"source,omitempty"`
	Version       string `json:"version,omitempty"`
	// VersionB36 is the base36-encoded form of Version, used by templates
	// to build short /p/?v=<b36> permalinks without runtime conversion.
	VersionB36 string `json:"v,omitempty"`
	Notes      string `json:"notes,omitempty"`
	// Book is the prayerbook this prayer's native PBS entry belongs to
	// (e.g. "mul-NA:bp" for an Otjiherero prayer in the Namibian compilation).
	// Used to compute the default book for the language; also surfaced to
	// the client so /p/?v= can show "Part of: <book>" navigation.
	Book         string             `json:"book,omitempty"`
	AltSources   []PrayerSource     `json:"alt_sources,omitempty"`  // additional sources for same prayer
	BookCats     map[string]BookCat `json:"book_cats,omitempty"`    // prayerbook code → category assignment
	Translations []LangRef          `json:"translations,omitempty"` // other languages with this phelps code
	// Lang is the real writings.language of this row. Only set in the
	// synthetic 'orig' collection, where prayers from several original
	// languages (ar/fa/ota/en/tr) share one file and need badges.
	Lang string `json:"lang,omitempty"`
}

// SubCode is one passage within a base PIN (e.g. BH01313NAM within BH01313).
// Translations contains only language refs — prayer text lives in the per-language files.
type SubCode struct {
	Code          string       `json:"code"`
	Anchor        string       `json:"anchor"` // lowercase mnemonic suffix (e.g. "nam"), "" for base codes
	Title         string       `json:"title,omitempty"`
	FirstLine     string       `json:"first_line,omitempty"`      // English first line
	FirstLineOrig string       `json:"first_line_orig,omitempty"` // original-language first line
	Language      string       `json:"language,omitempty"`        // original language (Ara, Per, Eng, …)
	WordCount     string       `json:"word_count,omitempty"`
	Subjects      string       `json:"subjects,omitempty"`
	Notes         string       `json:"notes,omitempty"`
	FullTextParts []string     `json:"full_text_parts,omitempty"` // English full text chunks from inventory_fulltext
	Translations  []LangRef    `json:"translations"`              // languages that have this code; no text here
	WritingRefs   []WritingRef `json:"writing_refs,omitempty"`    // writings pages containing this code
	Refs          []InvRef     `json:"refs,omitempty"`            // sources & study refs from inventory_refs
}

// InvRef is one normalized reference from the inventory_refs table:
// a manuscript scan, publication, official translation, or musical rendition.
type InvRef struct {
	Kind    string `json:"kind"`              // manuscript | publication | translation | music
	Code    string `json:"code"`              // e.g. AQA7#402 p.186, INBA92:089, PM#165
	Source  string `json:"source,omitempty"`  // compilation/source code, e.g. AQA7, INBA92
	Locator string `json:"locator,omitempty"` // page/item within the source
	URL     string `json:"url,omitempty"`     // deep link (afnanlibrary scan page, bahai.org ref, …)
}

// WritingRef links to a writings page where this code appears
type WritingRef struct {
	Type     string `json:"type"`      // writing type key (e.g. "tablets", "hidden-words")
	TypeName string `json:"type_name"` // display name
	Language string `json:"language"`  // language code
	LangName string `json:"lang_name"` // language display name
}

// PhelpsFile is written to assets/phelps/{base_pin}.json; groups all sub-codes.
type PhelpsFile struct {
	PIN      string    `json:"pin"`
	SubCodes []SubCode `json:"subcodes"`
}

// InventoryEntry for the concordance JSON served to the client
type InventoryEntry struct {
	PIN              string    `json:"pin"`
	Title            string    `json:"title,omitempty"`
	FirstLine        string    `json:"first_line"`
	FirstLineOrig    string    `json:"first_line_orig,omitempty"`
	Language         string    `json:"language,omitempty"`
	WordCount        string    `json:"word_count,omitempty"`
	Subjects         string    `json:"subjects,omitempty"`
	Notes            string    `json:"notes,omitempty"`
	Prefix           string    `json:"prefix"`
	TranslationCount int       `json:"translations,omitempty"` // number of translated versions
	Langs            []LangRef `json:"langs,omitempty"`        // language refs for translated versions
}

var rtlLangs = map[string]bool{
	"ar": true, "fa": true, "ur": true, "he": true, "ug": true,
}

func main() {
	flag.Parse()
	log.Printf("Dolt repo: %s", *doltDir)
	log.Printf("Hugo site: %s", *outDir)

	dataDir := filepath.Join(*outDir, "data")
	assetsDir := filepath.Join(*outDir, "assets")
	staticDir := filepath.Join(*outDir, "static", "data")
	staticPhelpsDir := filepath.Join(*outDir, "static", "data", "phelps")
	for _, dir := range []string{
		dataDir,
		filepath.Join(assetsDir, "prayers"),
		staticDir,
		staticPhelpsDir,
	} {
		must(os.MkdirAll(dir, 0755))
	}

	// 1. Languages
	log.Println("→ languages...")
	langs := queryLanguages()

	// Build lang name lookup from ALL languages (not just prayer languages)
	langNames := map[string]string{}
	for _, l := range langs {
		langNames[l.Code] = l.Name
	}
	// Also load names for languages that only have writings (no prayers)
	allLangRows := doltQuery(`SELECT langcode, name FROM languages WHERE inlang='en'`)
	for _, row := range allLangRows[1:] {
		if len(row) >= 2 && langNames[row[0]] == "" {
			langNames[row[0]] = row[1]
		}
	}

	// 2a. First pass: one bulk query for all prayers across all languages
	log.Println("→ prayers (bulk query, all languages)...")
	allPrayers := queryAllPrayers() // langCode → prayers

	// 2a'. Synthetic 'orig' language: prayers shown in their original
	// language(s), driven by the original_language key table in Dolt
	// (PIN → languages; inventory-independent, explicit + overridable).
	// A row joins per joinsOrig: original language, or fa-labelled row
	// carrying the Arabic original. Display name from i18n language/orig.
	log.Println("→ synthesizing 'orig' (original-language) collection...")
	if origPrayers := buildOrigCollection(allPrayers); len(origPrayers) > 0 {
		allPrayers["orig"] = origPrayers
		origName := origLanguageName()
		langNames["orig"] = origName
		distinct := map[string]bool{}
		for _, p := range origPrayers {
			distinct[p.Phelps] = true
		}
		// RTL: the collection is dominated by ar/fa originals; per-prayer
		// Lang badges let the client refine direction per text.
		langs = append(langs, Language{Code: "orig", Name: origName, PrayerCount: len(distinct), RTL: true})
		sort.Slice(langs, func(i, j int) bool { return langs[i].Name < langs[j].Name })
		log.Printf("  orig: %d prayers (%d distinct codes)", len(origPrayers), len(distinct))
	} else {
		log.Println("  orig: original_language table empty or absent — skipped")
	}

	writeJSON(filepath.Join(dataDir, "languages.json"), langs)
	writeJSON(filepath.Join(staticDir, "languages.json"), langs)
	log.Printf("  %d languages", len(langs))
	phelpsLangs := map[string][]LangRef{} // phelps full code → deduped lang refs
	phelpsLangsSeen := map[string]map[string]bool{}
	for langCode, prayers := range allPrayers {
		for _, p := range prayers {
			if p.Phelps == "" {
				continue
			}
			if phelpsLangsSeen[p.Phelps] == nil {
				phelpsLangsSeen[p.Phelps] = map[string]bool{}
			}
			if phelpsLangsSeen[p.Phelps][langCode] {
				continue
			}
			phelpsLangsSeen[p.Phelps][langCode] = true
			phelpsLangs[p.Phelps] = append(phelpsLangs[p.Phelps], LangRef{
				Language: langCode,
				LangName: langNames[langCode],
			})
		}
		log.Printf("  %s: %d prayers", langCode, len(prayers))
	}

	// 2b. Second pass: write per-language JSON with "Also in:" translation lists + prayerbooks
	log.Println("→ loading all prayerbook category assignments (single query)...")
	allBookCats, allPrayerbooks, allBooks := queryAllBookCats(allPrayers)
	siblings := loadLanguageGroups()
	log.Printf("  loaded language-group siblings for %d languages", len(siblings))
	log.Printf("  book_cats loaded for %d languages, %d total prayerbooks", len(allBookCats), len(allBooks))
	writeJSON(filepath.Join(dataDir, "prayerbooks.json"), allBooks)
	// Also expose the index as a static file so client-side code (e.g. /p/?v=)
	// can fetch it without round-tripping through Hugo's site.Data.
	must(os.MkdirAll(staticDir, 0755))
	writeJSON(filepath.Join(staticDir, "prayerbooks.json"), allBooks)

	log.Println("→ prayers by language (pass 2: writing)...")
	for _, lang := range langs {
		prayers := allPrayers[lang.Code]
		bookCatsMap := allBookCats[lang.Code]
		prayerbooks := allPrayerbooks[lang.Code]

		for i, p := range prayers {
			if refs, ok := phelpsLangs[p.Phelps]; ok {
				others := make([]LangRef, 0, len(refs)-1)
				for _, r := range refs {
					if r.Language != lang.Code {
						others = append(others, r)
					}
				}
				prayers[i].Translations = others
			}
			if bc, ok := bookCatsMap[p.Phelps]; ok {
				prayers[i].BookCats = bc
			}
		}
		langFile := LangFile{
			Prayers:     prayers,
			Prayerbooks: prayerbooks,
			DefaultBook: pickDefaultBook(lang.Code, prayerbooks, prayers, siblings),
		}
		writeJSON(filepath.Join(assetsDir, "prayers", lang.Code+".json"), langFile)
		// Also write to static/ for client-side JS fetch (daily devotions page)
		must(os.MkdirAll(filepath.Join(staticDir, "prayers"), 0755))
		writeJSON(filepath.Join(staticDir, "prayers", lang.Code+".json"), langFile)
	}

	// Per-prayer permalink index: version UUID → [lang, phelps]
	// Used by /p/?v=<uuid> to look up which language file holds the rendering.
	log.Println("→ version index for /p/?v=<uuid> permalinks...")
	versionIndex := map[string][]string{}
	for langCode, prayers := range allPrayers {
		// orig rows are copies of rows already indexed under their real
		// language — indexing them again would make /p/?v= permalinks
		// resolve to "orig" nondeterministically (map iteration order).
		if langCode == "orig" {
			continue
		}
		for _, p := range prayers {
			if p.Version != "" {
				versionIndex[p.Version] = []string{langCode, p.Phelps}
			}
			// Also index alternate sources' versions (same prayer text from
			// llm-translation, etc.) so permalinks to those resolve too.
			for _, alt := range p.AltSources {
				if alt.Version != "" {
					if _, exists := versionIndex[alt.Version]; !exists {
						versionIndex[alt.Version] = []string{langCode, p.Phelps}
					}
				}
			}
		}
	}
	log.Printf("  %d version UUIDs indexed", len(versionIndex))
	writeJSON(filepath.Join(staticDir, "version_index.json"), versionIndex)

	// Per-prayerbook view: /book/ overview + /book/?b=<code> shell uses
	// /data/book/<safe>.json which contains the prayers IN that book in
	// their actual languages (so multilingual books like mul-NA:bp render
	// hz/kj/diu/naq prayers together with language badges).
	log.Println("→ per-book JSON for /book/...")
	writePerBookJSON(staticDir, assetsDir, allBookCats, allPrayers, allBooks, phelpsLangs)

	// 3. Group phelps codes by base PIN (strips trailing 3-char alpha mnemonic suffix)
	log.Println("→ grouping phelps codes by base PIN...")
	basePINMap := map[string][]string{} // basePin → sorted list of full codes (from prayers)
	for pin := range phelpsLangs {
		base := basePINKey(pin)
		basePINMap[base] = append(basePINMap[base], pin)
	}
	for base := range basePINMap {
		sort.Strings(basePINMap[base])
	}
	log.Printf("  %d base PINs from %d full codes", len(basePINMap), len(phelpsLangs))

	// 4. Inventory → static/data/ (JS search) + in-memory map
	log.Println("→ inventory...")
	inventory := queryInventory()
	log.Printf("  %d inventory entries", len(inventory))

	// Enrich inventory with translation counts and build lookup map.
	// Translation count + lang chips on the inventory page come from
	// inventory_fulltext (which languages actually have full text available),
	// not from the writings/prayerbook table.
	fulltextLangs := queryFullTextLanguages(langNames)
	invMap := map[string]InventoryEntry{}
	invBasePINMap := map[string][]string{} // basePin → sorted list of full inventory codes
	for i, e := range inventory {
		langs := fulltextLangs[e.PIN]
		inventory[i].TranslationCount = len(langs)
		if len(langs) > 0 {
			inventory[i].Langs = langs
		}
		invMap[e.PIN] = inventory[i]
		base := basePINKey(e.PIN)
		invBasePINMap[base] = append(invBasePINMap[base], e.PIN)
	}
	for base := range invBasePINMap {
		sort.Strings(invBasePINMap[base])
	}
	// 4b. Add uncategorized codes (TMP, X-codes, UH/UHR) from writings table
	// These don't exist in the inventory table but should be searchable
	log.Println("→ uncategorized codes (TMP, X, UH)...")
	uncatCodes := queryUncategorized()
	invPINs := map[string]bool{}
	for _, e := range inventory {
		invPINs[e.PIN] = true
	}
	added := 0
	for _, e := range uncatCodes {
		if invPINs[e.PIN] {
			continue // already in inventory
		}
		langs := phelpsLangs[e.PIN]
		e.TranslationCount = len(langs)
		if len(langs) > 0 {
			e.Langs = langs
		}
		inventory = append(inventory, e)
		invMap[e.PIN] = e
		invPINs[e.PIN] = true
		added++
	}
	log.Printf("  %d uncategorized codes added to inventory", added)

	writeJSON(filepath.Join(staticDir, "inventory.json"), inventory)

	// 5. Write phelps files grouped by base PIN (lang refs only, no prayer text)
	// Only generate static pages for PINs that have at least one matching prayer.
	// Cloudflare Pages has a 20K file limit; inventory-only PINs are served via
	// the inventory search (/phelps/?pin=XX) instead of individual static pages.
	log.Println("→ loading inventory fulltext (English reference text chunks)...")
	fullTexts := queryFullText()
	log.Printf("  %d fulltext entries", len(fullTexts))

	log.Println("→ loading inventory refs (sources & study links)...")
	invRefs := queryRefs()
	log.Printf("  %d PINs have refs", len(invRefs))

	log.Println("→ writing phelps files grouped by base PIN...")
	for base, codes := range basePINMap {
		// Also include any inventory-only sub-codes under this same base PIN
		codeSet := map[string]bool{}
		for _, c := range codes {
			codeSet[c] = true
		}
		for _, c := range invBasePINMap[base] {
			codeSet[c] = true
		}
		allCodes := make([]string, 0, len(codeSet))
		for c := range codeSet {
			allCodes = append(allCodes, c)
		}
		sort.Strings(allCodes)

		var subcodes []SubCode
		for _, code := range allCodes {
			inv := invMap[code]
			anchor := strings.ToLower(strings.TrimPrefix(code, base))
			trans := phelpsLangs[code]
			if trans == nil {
				trans = []LangRef{}
			}
			subcodes = append(subcodes, SubCode{
				Code:          code,
				Anchor:        anchor,
				Title:         inv.Title,
				FirstLine:     inv.FirstLine,
				FirstLineOrig: inv.FirstLineOrig,
				Language:      inv.Language,
				WordCount:     inv.WordCount,
				Subjects:      inv.Subjects,
				Notes:         inv.Notes,
				FullTextParts: fullTexts[code],
				Translations:  trans,
				Refs:          invRefs[code],
			})
		}
		pf := PhelpsFile{
			PIN:      base,
			SubCodes: subcodes,
		}
		safe := strings.ToLower(base)
		// Write to static/ for client-side JS rendering via detail.html
		writeJSON(filepath.Join(staticPhelpsDir, safe+".json"), pf)
	}

	// 6. Writings (non-prayer texts: hidden_words, aqdas, iqan, etc.)
	log.Println("→ writings...")
	writingRefs := generateWritings(assetsDir, dataDir, staticDir, langNames)
	log.Printf("  writing refs: %d base codes have backlinks", len(writingRefs))

	// 6a'. Documents index: collections + type defs + alignment works,
	// grouped/searchable at /documents/ so new compilations are reachable
	// without growing the menu.
	generateDocuments(dataDir, staticDir)

	// 6b. Authors by Phelps prefix (signature on detail/single pages).
	// data/authors.json is consumed at build time by Hugo templates
	// (site.Data.authors); static-served copy is fetched at runtime by JS.
	log.Println("→ authors...")
	authors := loadAuthorsByPrefix()
	writeJSON(filepath.Join(dataDir, "authors.json"), authors)
	writeJSON(filepath.Join(staticDir, "authors.json"), authors)
	log.Printf("  authors: %d prefixes", len(authors))

	// 7. Enrich phelps files with writing backlinks
	if len(writingRefs) > 0 {
		log.Println("→ enriching phelps files with writing backlinks...")
		enriched := 0

		// Collect all base codes that have phelps files (from prayers + inventory)
		allBases := map[string]bool{}
		for base := range basePINMap {
			allBases[base] = true
		}
		for base := range invBasePINMap {
			allBases[base] = true
		}

		for base := range allBases {
			safe := strings.ToLower(base)
			path := filepath.Join(staticPhelpsDir, safe+".json")
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var pf PhelpsFile
			if err := json.Unmarshal(data, &pf); err != nil {
				continue
			}
			changed := false
			for i, sc := range pf.SubCodes {
				codeBase := writingBaseCode(sc.Code)
				if refs, ok := writingRefs[codeBase]; ok {
					pf.SubCodes[i].WritingRefs = refs
					changed = true
				}
			}
			if changed {
				writeJSON(path, pf)
				enriched++
			}
		}
		log.Printf("  enriched %d phelps files", enriched)

		// 8. Create phelps files for writing-only base codes that don't have one yet
		log.Println("→ creating phelps files for writing-only codes...")
		created := 0
		for base, refs := range writingRefs {
			safe := strings.ToLower(base)
			path := filepath.Join(staticPhelpsDir, safe+".json")
			if _, err := os.Stat(path); err == nil {
				continue // already exists
			}
			// Look up inventory metadata if available
			inv := invMap[base]
			pf := PhelpsFile{
				PIN: base,
				SubCodes: []SubCode{{
					Code:          base,
					Title:         inv.Title,
					FirstLine:     inv.FirstLine,
					FirstLineOrig: inv.FirstLineOrig,
					Language:      inv.Language,
					WordCount:     inv.WordCount,
					Subjects:      inv.Subjects,
					Notes:         inv.Notes,
					Refs:          invRefs[base],
					Translations:  []LangRef{},
					WritingRefs:   refs,
				}},
			}
			writeJSON(path, pf)
			writeJSON(filepath.Join(staticPhelpsDir, safe+".json"), pf)
			created++
		}
		log.Printf("  created %d writing-only phelps files", created)
	}

	// 8. Search index — full text excerpts for client-side search
	// Only one entry per phelps code per language (deduplicated)
	log.Println("→ search index...")
	type SearchEntry struct {
		Phelps   string `json:"p"`
		Language string `json:"l"`
		LangName string `json:"ln,omitempty"`
		Text     string `json:"t"` // first ~150 chars, stripped of HTML
		Category string `json:"c,omitempty"`
		Link     string `json:"u"` // URL to view this prayer
	}
	var searchEntries []SearchEntry
	searchSeen := map[string]bool{} // "phelps|lang" → already added
	for langCode, prayers := range allPrayers {
		for _, p := range prayers {
			if p.Phelps == "" || p.Source == "llm-translation" {
				continue
			}
			key := p.Phelps + "|" + langCode
			if searchSeen[key] {
				continue
			}
			searchSeen[key] = true
			text := stripHTML(p.Text)
			if len([]rune(text)) > 150 {
				text = string([]rune(text)[:150])
			}
			if text == "" {
				continue
			}
			cat := p.Category
			link := "/prayers/" + langCode + "/#" + p.Phelps
			searchEntries = append(searchEntries, SearchEntry{
				Phelps:   p.Phelps,
				Language: langCode,
				LangName: langNames[langCode],
				Text:     text,
				Category: cat,
				Link:     link,
			})
		}
	}
	// Also add writings — only first paragraph per base code per language
	writingRows := doltQuery(`
		SELECT w.phelps, w.language, LEFT(w.text, 400) as text, w.type
		FROM writings w
		INNER JOIN (
			SELECT MIN(phelps) as first_phelps, language, type
			FROM writings
			WHERE type IS NOT NULL AND type <> 'prayer'
			AND phelps IS NOT NULL AND phelps <> ''
			GROUP BY LEFT(phelps, 7), language, type
		) g ON w.phelps = g.first_phelps AND w.language = g.language AND w.type = g.type
		ORDER BY w.phelps, w.language
	`)
	// db_type → section key/title from the i18n table (writings/<type> defs),
	// so every section defined there is searchable — no hardcoded whitelist.
	// When several sections share a db_type (esw and lawh both map to lawh),
	// the section whose key equals the db_type wins; otherwise first by order.
	writingTypeNames := map[string]string{}
	writingTypeKeys := map[string]string{}
	for _, wt := range loadWritingTypes() {
		dbt := wt.DBType
		if dbt == "" || dbt == "null" {
			continue
		}
		if cur, ok := writingTypeKeys[dbt]; ok && cur == dbt {
			continue // identity mapping already claimed this db_type
		}
		if _, ok := writingTypeKeys[dbt]; !ok || wt.Key == dbt {
			writingTypeKeys[dbt] = wt.Key
			writingTypeNames[dbt] = wt.Title
		}
	}
	skippedTypes := map[string]int{}
	for _, row := range writingRows[1:] {
		if len(row) < 4 {
			continue
		}
		phelps, lang, text, wtype := row[0], row[1], row[2], row[3]
		text = stripHTML(text)
		if len([]rune(text)) > 300 {
			text = string([]rune(text)[:300])
		}
		if text == "" {
			continue
		}
		key := writingTypeKeys[wtype]
		if key == "" {
			skippedTypes[wtype]++
			continue
		}
		link := "/writings/" + key + "/" + lang + "/#" + phelps
		searchEntries = append(searchEntries, SearchEntry{
			Phelps:   phelps,
			Language: lang,
			LangName: langNames[lang],
			Text:     text,
			Category: writingTypeNames[wtype],
			Link:     link,
		})
	}
	// Works we hold only in a language most people cannot read are, in practice,
	// unfindable: 1,807 of the works in the corpus have no English row at all.
	// The inventory carries an English FIRST LINE for nearly all of them, so a
	// searcher can at least reach the work and see what it is. This invents no
	// translation — it is the catalogue's own description, marked as such, and
	// it is skipped the moment a real English row exists.
	firstLineRows := doltQuery("SELECT PIN, `First line (translated)` FROM inventory WHERE `First line (translated)` IS NOT NULL AND `First line (translated)` <> ''")
	firstLine := make(map[string]string, len(firstLineRows))
	for _, r := range firstLineRows[1:] {
		if len(r) >= 2 {
			firstLine[r[0]] = r[1]
		}
	}
	haveEnglish := map[string]bool{}
	for k := range searchSeen {
		if strings.HasSuffix(k, "|en") {
			haveEnglish[strings.TrimSuffix(k, "|en")] = true
		}
	}
	firstLineAdded := 0
	for _, r := range doltQuery("SELECT DISTINCT phelps FROM writings WHERE phelps IS NOT NULL AND phelps <> ''")[1:] {
		if len(r) < 1 || haveEnglish[r[0]] {
			continue
		}
		// Only for codes that ARE their base. A mnemonic names an excerpt and a
		// segment names a slice; the inventory first line describes the whole
		// tablet, so attaching it there would claim the wrong extent — the exact
		// identity-versus-extent confusion the method warns about.
		c := phelpscode.Parse(r[0])
		if c.Mnemonic != "" || len(c.Parts) > 0 || r[0] != c.Base {
			continue
		}
		fl := firstLine[c.Base]
		if fl == "" {
			continue
		}
		if len([]rune(fl)) > 150 {
			fl = string([]rune(fl)[:150])
		}
		searchEntries = append(searchEntries, SearchEntry{
			Phelps:   r[0],
			Language: "en",
			LangName: "English",
			Text:     fl,
			Category: "First line only — no English translation held",
			Link:     "/phelps/" + strings.ToLower(c.Base) + "/",
		})
		firstLineAdded++
	}
	log.Printf("  %d works reachable in English by inventory first line only", firstLineAdded)

	writeJSON(filepath.Join(staticDir, "search.json"), searchEntries)
	log.Printf("  %d search entries", len(searchEntries))

	// 8b. Full-text search files — one per language, EVERY coded row's
	// complete text (prayers and writings paragraphs alike), so client-side
	// search can cover all text. Lazy-loaded by the search page per language;
	// results group by Base and deep-link via Link into the right page.
	log.Println("→ full-text search files...")
	ftDir := filepath.Join(staticDir, "searchtext")
	os.MkdirAll(ftDir, 0755)
	type FTEntry struct {
		Phelps string `json:"p"`
		Base   string `json:"b"`
		Text   string `json:"t"`
		Cat    string `json:"c,omitempty"`
		Link   string `json:"u"`
	}
	allRows := doltQuery(`SELECT language, phelps, text, IFNULL(type,'') FROM writings WHERE phelps IS NOT NULL AND phelps <> '' AND language IS NOT NULL AND language <> '' AND text IS NOT NULL`)
	entriesByLang := map[string][]FTEntry{}
	for _, row := range allRows[1:] {
		if len(row) < 4 {
			continue
		}
		lang, phelps, text, wtype := row[0], row[1], stripHTML(row[2]), row[3]
		if text == "" {
			continue
		}
		base := phelps
		if len(base) > 7 {
			base = base[:7]
		}
		var link, cat string
		if wtype == "" || wtype == "prayer" {
			link = "/prayers/" + lang + "/#" + phelps
		} else {
			key := writingTypeKeys[wtype]
			if key == "" {
				// A coded text with no browse section is still a work and
				// must stay searchable — dropping it made 248 INBA-typed
				// standalone tablets unfindable, and they belong to no book
				// to be browsed under. Point at the code's own page instead.
				skippedTypes[wtype]++
				link = "/phelps/" + strings.ToLower(phelpscode.Parse(phelps).Base) + "/"
			} else {
				link = "/writings/" + key + "/" + lang + "/#" + phelps
				cat = writingTypeNames[wtype]
			}
		}
		entriesByLang[lang] = append(entriesByLang[lang], FTEntry{Phelps: phelps, Base: base, Text: text, Cat: cat, Link: link})
	}
	ftTotal, ftFiles := 0, 0
	for lang, entries := range entriesByLang {
		writeJSON(filepath.Join(ftDir, lang+".json"), entries)
		ftTotal += len(entries)
		ftFiles++
	}
	log.Printf("  %d full-text entries across %d language files", ftTotal, ftFiles)
	for wtype, n := range skippedTypes {
		log.Printf("  ⓘ search: %d entries linked to /phelps/ — type %q has no writings/<type> i18n def", n, wtype)
	}

	// 8. Generate prayer explorer: one entry per phelps code with translation count
	log.Println("→ generating prayer explorer (grouped by phelps, sorted by translation count)...")
	type ExplorerEntry struct {
		Phelps   string   `json:"p"`
		Count    int      `json:"n"`
		Langs    []string `json:"l"`
		First    string   `json:"f,omitempty"`
		Title    string   `json:"t,omitempty"`
		Subjects string   `json:"s,omitempty"`
	}
	explorerMap := map[string]*ExplorerEntry{}
	for _, e := range searchEntries {
		ee, ok := explorerMap[e.Phelps]
		if !ok {
			ee = &ExplorerEntry{Phelps: e.Phelps}
			explorerMap[e.Phelps] = ee
		}
		// Add language if not already present
		found := false
		for _, l := range ee.Langs {
			if l == e.Language {
				found = true
				break
			}
		}
		if !found {
			ee.Langs = append(ee.Langs, e.Language)
			ee.Count = len(ee.Langs)
		}
	}
	// Also add prayer entries (some may not be in search index)
	for pin, langs := range phelpsLangs {
		ee, ok := explorerMap[pin]
		if !ok {
			ee = &ExplorerEntry{Phelps: pin}
			explorerMap[pin] = ee
		}
		for _, lr := range langs {
			found := false
			for _, l := range ee.Langs {
				if l == lr.Language {
					found = true
					break
				}
			}
			if !found {
				ee.Langs = append(ee.Langs, lr.Language)
			}
		}
		ee.Count = len(ee.Langs)
	}
	// Enrich with inventory data
	for pin, ee := range explorerMap {
		if inv, ok := invMap[pin]; ok {
			ee.First = inv.FirstLine
			ee.Title = inv.Title
			ee.Subjects = inv.Subjects
		}
	}
	// Sort by count desc
	explorerList := make([]ExplorerEntry, 0, len(explorerMap))
	for _, ee := range explorerMap {
		sort.Strings(ee.Langs)
		explorerList = append(explorerList, *ee)
	}
	sort.Slice(explorerList, func(i, j int) bool {
		if explorerList[i].Count != explorerList[j].Count {
			return explorerList[i].Count > explorerList[j].Count
		}
		return explorerList[i].Phelps < explorerList[j].Phelps
	})
	writeJSON(filepath.Join(staticDir, "explorer.json"), explorerList)
	log.Printf("  %d explorer entries", len(explorerList))

	writeQualityReport(dataDir)

	log.Println("Done!")
}

// BookPrayer is one prayer entry inside a per-book JSON file.
type BookPrayer struct {
	Phelps       string             `json:"phelps"`
	Lang         string             `json:"lang"`
	LangName     string             `json:"lang_name,omitempty"`
	Name         string             `json:"name,omitempty"`
	Text         string             `json:"text"`
	Source       string             `json:"source,omitempty"` // which source the displayed text came from
	Category     string             `json:"category,omitempty"`
	CatOrder     int                `json:"cat_order,omitempty"`
	OrderInCat   int                `json:"order_in_cat,omitempty"`
	Version      string             `json:"version,omitempty"`
	VersionB36   string             `json:"v,omitempty"`
	BookCats     map[string]BookCat `json:"book_cats,omitempty"`    // prayerbook code → category assignment
	Translations []LangRef          `json:"translations,omitempty"` // other languages with this phelps code
	AltSources   []PrayerSource     `json:"alt_sources,omitempty"`  // the other-source text variants for this prayer
}

// BookFile is the top-level structure written to /data/book/<safe>.json.
type BookFile struct {
	Code    string         `json:"code"`
	Name    string         `json:"name"`
	Prayers []BookPrayer   `json:"prayers"`
	LangSet map[string]int `json:"lang_counts"`
}

// BookOverview is one entry in /data/books.json (the /book/ index page).
type BookOverview struct {
	Code        string         `json:"code"`
	Name        string         `json:"name"`
	PrayerCount int            `json:"count"`
	LangCounts  map[string]int `json:"langs"`
	Categories  []string       `json:"categories"`
}

// safeBookCode replaces characters that are awkward in filenames or URLs and
// lowercases the result so it matches Hugo's lowercased page paths.
// `mul-NA:bp` → `mul-na-bp`.
func safeBookCode(code string) string {
	return strings.ToLower(strings.ReplaceAll(code, ":", "-"))
}

// writePerBookJSON emits /data/book/<safe>.json for every prayerbook plus
// /data/books.json index. Each per-book file lists prayers in their actual
// languages so multilingual compilations (mul-NA:bp etc.) render with mixed
// content; single-language books look the same as the per-language pages
// they were extracted from but are addressable as a book entity.
//
// Source of truth is a direct join PBS↔writings via source_id, since that's
// what defines membership of a writings row in a book. Going through the
// allBookCats map would over-attribute (it tracks phelps→book without
// remembering which writings.language each PBS row was for).
func writePerBookJSON(staticDir, assetsDir string,
	allBookCats map[string]map[string]map[string]BookCat,
	allPrayers map[string][]Prayer,
	allBooks []BookRef,
	phelpsLangs map[string][]LangRef,
) {
	must(os.MkdirAll(filepath.Join(staticDir, "prayers"), 0755))
	must(os.MkdirAll(filepath.Join(assetsDir, "prayers"), 0755))

	langName := map[string]string{}
	for _, l := range loadLanguagesForBooks() {
		langName[l.Code] = l.Name
	}

	byLangPhelps := map[string]map[string]Prayer{}
	for lang, prayers := range allPrayers {
		m := make(map[string]Prayer, len(prayers))
		for _, p := range prayers {
			m[p.Phelps] = p
		}
		byLangPhelps[lang] = m
	}

	type entry struct {
		lang, phelps, cat string
		catOrd, ordInCat  int
	}
	bookEntries := map[string][]entry{}
	// JOIN on phelps + language (derived from source_language prefix) instead of
	// source_id+source. The old form excluded bpapp-only writings since those
	// have source='bahaiprayers.app' and a different source_id space.
	// Use DISTINCT to dedupe when a phelps has multiple writings rows in the
	// same language (e.g. bahaiprayers.net + bahaiprayers.app variants).
	// Multilingual books (mul-*, nai-*) carry a DIFFERENT language per entry
	// that is NOT derivable from the source_language prefix (e.g. "mul-NA",
	// "nai-CA" are not real writings.language values). For those, resolve the
	// exact scraped writings row via pbs.version (each PBS row stores the
	// writings PK it came from). For every other book keep the original
	// phelps + prefix-language join so behaviour and :bpapp/:bpnet variant
	// deduping stay unchanged. Without this, multilingual books rendered 0
	// prayers (the prefix never matched a real language).
	rows := doltQuery(`
		SELECT DISTINCT pbs.source_language,
		       CASE WHEN pbs.source_language LIKE 'mul-%'
		             OR pbs.source_language LIKE 'nai-%'
		            THEN wv.language ELSE wf.language END AS lang,
		       pbs.phelps_code,
		       COALESCE(pbs.category_name,''),
		       COALESCE(pbs.category_order,0),
		       COALESCE(pbs.order_in_category,0)
		FROM prayer_book_structure pbs
		LEFT JOIN writings wv ON wv.version = pbs.version
		LEFT JOIN writings wf ON wf.phelps = pbs.phelps_code
		     AND wf.language = SUBSTRING_INDEX(pbs.source_language, ':', 1)
		WHERE pbs.phelps_code IS NOT NULL AND pbs.phelps_code <> ''
		  AND COALESCE(CASE WHEN pbs.source_language LIKE 'mul-%'
		                     OR pbs.source_language LIKE 'nai-%'
		                    THEN wv.version ELSE wf.version END, '') <> ''
	`)
	for _, r := range rows[1:] {
		if len(r) < 6 {
			continue
		}
		catOrd, ordInCat := 0, 0
		fmt.Sscanf(r[4], "%d", &catOrd)
		fmt.Sscanf(r[5], "%d", &ordInCat)
		bookEntries[r[0]] = append(bookEntries[r[0]], entry{
			lang: r[1], phelps: r[2], cat: r[3],
			catOrd: catOrd, ordInCat: ordInCat,
		})
	}

	overviews := make([]BookOverview, 0, len(allBooks))
	for _, b := range allBooks {
		entries := bookEntries[b.Code]
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].catOrd != entries[j].catOrd {
				return entries[i].catOrd < entries[j].catOrd
			}
			if entries[i].ordInCat != entries[j].ordInCat {
				return entries[i].ordInCat < entries[j].ordInCat
			}
			return entries[i].phelps < entries[j].phelps
		})

		bp := make([]BookPrayer, 0, len(entries))
		langCounts := map[string]int{}
		catSet := map[string]bool{}
		for _, e := range entries {
			pmap := byLangPhelps[e.lang]
			if pmap == nil {
				continue
			}
			p, ok := pmap[e.phelps]
			if !ok {
				continue
			}
			// translations: other languages that have this phelps code
			var trans []LangRef
			if refs, ok := phelpsLangs[e.phelps]; ok {
				trans = make([]LangRef, 0, len(refs))
				for _, r := range refs {
					if r.Language != e.lang {
						trans = append(trans, r)
					}
				}
			}
			// book_cats: prayerbook category assignments for this phelps in this language
			var bcats map[string]BookCat
			if langMap := allBookCats[e.lang]; langMap != nil {
				if bc, ok := langMap[e.phelps]; ok {
					bcats = bc
				}
			}
			// Pick the text variant that matches THIS book's source convention:
			//   :bpapp → prefer source='bahaiprayers.app'
			//   :bpnet → prefer source='bahaiprayers.net' (the global default)
			// If a matching alt exists, swap it into primary and demote the
			// previous primary into alt_sources so the UI can offer switching.
			text, version, versionB36, srcUsed := p.Text, p.Version, p.VersionB36, p.Source
			alts := append([]PrayerSource(nil), p.AltSources...)
			preferredSrc := ""
			if strings.HasSuffix(b.Code, ":bpapp") {
				preferredSrc = "bahaiprayers.app"
			} else if strings.HasSuffix(b.Code, ":bpnet") {
				preferredSrc = "bahaiprayers.net"
			}
			if preferredSrc != "" && srcUsed != preferredSrc {
				for i, a := range alts {
					if a.Source == preferredSrc {
						// Promote alt → primary; push old primary into alts
						newAlts := []PrayerSource{{
							Source: srcUsed, Version: version, Text: text,
						}}
						newAlts = append(newAlts, alts[:i]...)
						newAlts = append(newAlts, alts[i+1:]...)
						text, version, srcUsed = a.Text, a.Version, a.Source
						versionB36 = uuidToBase36(a.Version)
						alts = newAlts
						break
					}
				}
			}
			bp = append(bp, BookPrayer{
				Phelps: e.phelps, Lang: e.lang, LangName: langName[e.lang],
				Name: p.Name, Text: text, Source: srcUsed, Category: e.cat,
				CatOrder: e.catOrd, OrderInCat: e.ordInCat,
				Version: version, VersionB36: versionB36,
				BookCats: bcats, Translations: trans, AltSources: alts,
			})
			langCounts[e.lang]++
			if e.cat != "" {
				catSet[e.cat] = true
			}
		}
		bf := BookFile{Code: b.Code, Name: b.Name, Prayers: bp, LangSet: langCounts}
		// Books live in the same namespace as language pages at /prayers/<safe>/.
		// safeBookCode does ':' → '-' and lowercases (matches Hugo URL paths).
		// assets/ copy is for Hugo's resources.Get during page generation;
		// static/ copy is for client-side fetch.
		safe := safeBookCode(b.Code)
		writeJSON(filepath.Join(staticDir, "prayers", safe+".json"), bf)
		writeJSON(filepath.Join(assetsDir, "prayers", safe+".json"), bf)

		cats := make([]string, 0, len(catSet))
		for c := range catSet {
			cats = append(cats, c)
		}
		sort.Strings(cats)
		overviews = append(overviews, BookOverview{
			Code: b.Code, Name: b.Name, PrayerCount: len(bp),
			LangCounts: langCounts, Categories: cats,
		})
	}
	sort.Slice(overviews, func(i, j int) bool { return overviews[i].Name < overviews[j].Name })
	_ = overviews // BookOverview is no longer surfaced; books and languages share /prayers/
	log.Printf("  wrote %d per-book JSON files", len(overviews))
}

// loadLanguagesForBooks pulls langcode→name (English) from the languages
// table — used by writePerBookJSON to label per-prayer language badges.
// Named distinctly from the unrelated `Language` consumers in main().
func loadLanguagesForBooks() []Language {
	rows := doltQuery(`
		SELECT langcode, name FROM languages WHERE inlang = 'en'
		ORDER BY langcode
	`)
	out := make([]Language, 0, len(rows)-1)
	for _, r := range rows[1:] {
		if len(r) < 2 {
			continue
		}
		out = append(out, Language{Code: r[0], Name: r[1]})
	}
	return out
}

// WritingType metadata for the writings index
type WritingType struct {
	Key          string        `json:"key"`
	Title        string        `json:"title"`
	Author       string        `json:"author"`
	AuthorPrefix string        `json:"author_prefix,omitempty"`
	ShowNames    bool          `json:"show_names,omitempty"`
	SingleBook   bool          `json:"single_book,omitempty"`
	Langs        []WritingLang `json:"langs"`
}

type WritingLang struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	Count int    `json:"count"`
	RTL   bool   `json:"rtl,omitempty"`
	Title string `json:"title,omitempty"` // localized writing-type title; falls back to en if absent
}

// WritingEntry is one paragraph/verse/section in a writing
type WritingEntry struct {
	Phelps       string `json:"phelps"`
	Name         string `json:"name,omitempty"`
	Text         string `json:"text"`
	Order        int    `json:"order"`                   // numeric position for sorting / range-selection
	Label        string `json:"label,omitempty"`         // display label; differs from Order for chapter:para works (Íqán: "1:1", "2:186")
	Chapter      string `json:"chapter,omitempty"`       // chapter/section label (e.g. "Part 1", "Arabic")
	ChapterOrder int    `json:"chapter_order,omitempty"` // 1-based chapter position within the work
}

// WritingBook groups entries under a book/tablet heading
type WritingBook struct {
	Base    string         `json:"base"`  // base Phelps code (e.g. BH02324)
	Title   string         `json:"title"` // book/tablet title from first entry's name
	Entries []WritingEntry `json:"entries"`
	// Related lists prayers that live INSIDE one of this book's tablets but
	// are not entries of the collection themselves — they matched only on the
	// base code (e.g. BH01313NAM inside PM §170's BH01313). Rendering them as
	// entries would claim they are the collection item, which is the
	// opening-match-is-not-extent error; they are linked out instead.
	Related []RelatedPrayer `json:"related,omitempty"`
}

// RelatedPrayer is a prayer-typed row that belongs to a book's tablet but not
// to the book itself. It carries no text: the reader is sent to /phelps/<code>/
// where every language of that prayer lives.
type RelatedPrayer struct {
	Phelps string `json:"phelps"`
	Base   string `json:"base"`            // parent tablet code (the collection member)
	Name   string `json:"name,omitempty"`  // row name, or a first-line snippet
	Title  string `json:"title,omitempty"` // parent tablet title, for single-book sections
}

// WritingLangFile is written to assets/writings/{type}/{lang}.json
type WritingLangFile struct {
	Books []WritingBook `json:"books"`
}

// WritingTypeDef is loaded from the i18n table (key = "writings/<type>", language = "en").
type WritingTypeDef struct {
	Key          string
	Title        string
	Author       string
	AuthorPrefix string
	DBType       string
	SingleBook   bool
	ShowNames    bool
	SplitParas   bool
}

// loadWritingTypes reads writings/<type> rows (lang=en) from the i18n table,
// ordered by the `order` field in the JSON value.
func loadWritingTypes() []WritingTypeDef {
	rows := doltQuery(`
		SELECT ` + "`key`" + `,
		       JSON_UNQUOTE(JSON_EXTRACT(value, '$.title')),
		       JSON_UNQUOTE(JSON_EXTRACT(value, '$.author')),
		       JSON_UNQUOTE(JSON_EXTRACT(value, '$.db_type')),
		       COALESCE(JSON_EXTRACT(value, '$.flags.single_book'), 'false'),
		       COALESCE(JSON_EXTRACT(value, '$.flags.show_names'),  'false'),
		       COALESCE(JSON_EXTRACT(value, '$.flags.split_paras'), 'false'),
		       CAST(JSON_EXTRACT(value, '$.order') AS UNSIGNED) AS ord,
		       COALESCE(JSON_UNQUOTE(JSON_EXTRACT(value, '$.author_prefix')), '')
		FROM i18n
		WHERE ` + "`key`" + ` LIKE 'writings/%'
		  AND ` + "`key`" + ` NOT LIKE 'writings/%/%'
		  AND language = 'en'
		ORDER BY ord
	`)
	var out []WritingTypeDef
	for _, row := range rows[1:] {
		if len(row) < 9 {
			continue
		}
		key := strings.TrimPrefix(row[0], "writings/")
		out = append(out, WritingTypeDef{
			Key:          key,
			Title:        row[1],
			Author:       row[2],
			DBType:       row[3],
			SingleBook:   row[4] == "true" || row[4] == "1",
			ShowNames:    row[5] == "true" || row[5] == "1",
			SplitParas:   row[6] == "true" || row[6] == "1",
			AuthorPrefix: row[8],
		})
	}
	return out
}

// loadWritingTypeTitles reads all writings/<type> rows (any language) from i18n
// and returns nested map[type_key][lang] = title.
func loadWritingTypeTitles() map[string]map[string]string {
	rows := doltQuery(`
		SELECT ` + "`key`" + `, language,
		       JSON_UNQUOTE(JSON_EXTRACT(value, '$.title'))
		FROM i18n
		WHERE ` + "`key`" + ` LIKE 'writings/%'
		  AND ` + "`key`" + ` NOT LIKE 'writings/%/%'
	`)
	out := map[string]map[string]string{}
	for _, row := range rows[1:] {
		if len(row) < 3 || row[2] == "" || row[2] == "NULL" {
			continue
		}
		key := strings.TrimPrefix(row[0], "writings/")
		if out[key] == nil {
			out[key] = map[string]string{}
		}
		out[key][row[1]] = row[2]
	}
	return out
}

// loadBookTitles reads writings/<type>/<base> rows from i18n and returns
// nested map[base][lang] = title. English row is used as fallback.
func loadBookTitles() map[string]map[string]string {
	rows := doltQuery(`
		SELECT ` + "`key`" + `, language,
		       JSON_UNQUOTE(JSON_EXTRACT(value, '$.title'))
		FROM i18n
		WHERE ` + "`key`" + ` LIKE 'writings/%/%'
	`)
	out := map[string]map[string]string{}
	for _, row := range rows[1:] {
		if len(row) < 3 || row[2] == "" || row[2] == "NULL" {
			continue
		}
		// key = "writings/<type>/<base>" — we only need <base>
		parts := strings.Split(row[0], "/")
		if len(parts) < 3 {
			continue
		}
		base := parts[2]
		if out[base] == nil {
			out[base] = map[string]string{}
		}
		out[base][row[1]] = row[2]
	}
	return out
}

// CollectionMeta describes one writing_collections row's display attributes.
type CollectionMeta struct {
	Label        string // display_label
	Chapter      string // chapter_label
	ChapterOrder int    // chapter_position
}

// loadCollectionMeta reads writing_collections and returns phelps → meta.
// Used by generateWritings() to attach human-facing labels and chapter
// groupings. When the same phelps appears in multiple collections we keep
// the first row encountered (collection_key, position order).
func loadCollectionMeta() map[string]CollectionMeta {
	rows := doltQuery(`
		SELECT phelps,
		       COALESCE(display_label, ''),
		       COALESCE(chapter_label, ''),
		       COALESCE(chapter_position, 0)
		FROM writing_collections
		WHERE phelps IS NOT NULL AND phelps <> ''
		ORDER BY collection_key, position
	`)
	out := map[string]CollectionMeta{}
	for _, row := range rows[1:] {
		if len(row) < 4 || row[0] == "" {
			continue
		}
		if _, ok := out[row[0]]; ok {
			continue
		}
		chOrder, _ := strconv.Atoi(row[3])
		out[row[0]] = CollectionMeta{
			Label:        row[1],
			Chapter:      row[2],
			ChapterOrder: chOrder,
		}
	}
	return out
}

// loadAuthorsByPrefix reads author/<prefix> rows from i18n and returns
// map[prefix][lang] = name. English is the canonical fallback.
//
// Rows may also carry an optional $.signature — the form used in the
// "— <Author>" line under prayer texts when it differs from the display
// name (e.g. 'Abdu'l-Bahá signed Tablets «ع ع»). Signatures land in a
// "_sig" sub-map ({prefix: {_sig: {lang: sig}}}); lang codes never start
// with "_", so existing byLang[lang] consumers are unaffected.
func loadAuthorsByPrefix() map[string]map[string]interface{} {
	rows := doltQuery(`
		SELECT ` + "`key`" + `, language,
		       JSON_UNQUOTE(JSON_EXTRACT(value, '$.name')),
		       COALESCE(JSON_UNQUOTE(JSON_EXTRACT(value, '$.signature')), '')
		FROM i18n
		WHERE ` + "`key`" + ` LIKE 'author/%'
	`)
	out := map[string]map[string]interface{}{}
	for _, row := range rows[1:] {
		if len(row) < 3 || row[2] == "" || row[2] == "NULL" {
			continue
		}
		prefix := strings.TrimPrefix(row[0], "author/")
		if out[prefix] == nil {
			out[prefix] = map[string]interface{}{}
		}
		out[prefix][row[1]] = row[2]
		if len(row) >= 4 && row[3] != "" && row[3] != "NULL" {
			sig, _ := out[prefix]["_sig"].(map[string]string)
			if sig == nil {
				sig = map[string]string{}
				out[prefix]["_sig"] = sig
			}
			sig[row[1]] = row[3]
		}
	}
	return out
}

// loadInventoryTitles returns phelps → inventory.Title for all rows that have
// a title. Used to enrich writings.name fields where the stored name is a
// generic "{type} N" placeholder.
func loadInventoryTitles() map[string]string {
	rows := doltQuery(`SELECT PIN, COALESCE(Title,'') FROM inventory WHERE PIN IS NOT NULL`)
	out := map[string]string{}
	for _, row := range rows[1:] {
		if len(row) < 2 || row[0] == "" || row[1] == "" {
			continue
		}
		out[row[0]] = row[1]
	}
	return out
}

// cleanWritingName strips a leading "{typeTitle} N" prefix when that's all
// the name carries (e.g. "Days of Remembrance 9" → ""), so the entry's
// display label (e.g. "DOR 9") doesn't have a redundant echo next to it.
// If the name is "{typeTitle} N: <real title>" the prefix is stripped to
// leave "<real title>".
var reTrailingNum = regexp.MustCompile(`^(.+?)\s+\d+(?::\s*(.*))?$`)

func cleanWritingName(name, typeTitle string) string {
	if name == "" || typeTitle == "" {
		return name
	}
	m := reTrailingNum.FindStringSubmatch(name)
	if m == nil {
		return name
	}
	if m[1] != typeTitle {
		return name
	}
	if len(m) >= 3 && m[2] != "" {
		return strings.TrimSpace(m[2])
	}
	return ""
}

// generateWritings returns a reverse index: base phelps code → []WritingRef
func generateWritings(assetsDir, dataDir, staticDir string, langNames map[string]string) map[string][]WritingRef {
	// Query all writing entries grouped by type and language
	rows := doltQuery(`
		SELECT type, language, phelps, COALESCE(name,''), text, COALESCE(source_id,'')
		FROM writings
		WHERE type IS NOT NULL AND type <> 'prayer'
		  AND phelps IS NOT NULL AND phelps <> ''
		ORDER BY type, language, CAST(REGEXP_REPLACE(source_id, '[^0-9]', '') AS UNSIGNED), phelps
	`)

	writingTypes := loadWritingTypes()
	sectionDBType := map[string]string{}
	for _, wt := range writingTypes {
		sectionDBType[wt.Key] = wt.DBType
	}

	// writing_related: rows adjudicated (per writing, not by rule) as prayers
	// that live INSIDE one of a section's tablets without being the section's
	// item. dbType → phelps → parent tablet code. They are linked out instead
	// of rendered as entries; see
	// data/tmp_research/writings_prayer_intruders_2026_08_03.md.
	relatedCodes := map[string]map[string]string{}
	for _, row := range doltQuery(`SELECT collection_key, phelps, COALESCE(parent_phelps,'') FROM writing_related`)[1:] {
		if len(row) < 3 {
			continue
		}
		dbt, ok := sectionDBType[row[0]]
		if !ok {
			continue
		}
		if relatedCodes[dbt] == nil {
			relatedCodes[dbt] = map[string]string{}
		}
		parent := row[2]
		if parent == "" {
			parent = writingBaseCode(row[1])
		}
		relatedCodes[dbt][row[1]] = parent
	}

	// Group: dbType → lang → []WritingEntry
	typeData := map[string]map[string][]WritingEntry{}
	// relatedIdx holds prayers routed out of the entry list:
	// dbType → lang → parent tablet code → items.
	relatedIdx := map[string]map[string]map[string][]RelatedPrayer{}
	relSeen := map[string]bool{}
	addRelated := func(dbt, lang, base, phelps, name, text string) {
		k := dbt + "\x00" + lang + "\x00" + phelps
		if relSeen[k] {
			return
		}
		relSeen[k] = true
		if name == "" {
			name = firstLineSnippet(text)
		}
		if relatedIdx[dbt] == nil {
			relatedIdx[dbt] = map[string]map[string][]RelatedPrayer{}
		}
		if relatedIdx[dbt][lang] == nil {
			relatedIdx[dbt][lang] = map[string][]RelatedPrayer{}
		}
		relatedIdx[dbt][lang][base] = append(relatedIdx[dbt][lang][base],
			RelatedPrayer{Phelps: phelps, Base: base, Name: name})
	}
	// Track phelps already emitted per (section, lang) to avoid duplicates when
	// the collection-membership second pass below adds rows.
	emitted := map[string]map[string]map[string]bool{}
	addEntry := func(section, lang, phelps, name, text string) {
		if parent, ok := relatedCodes[section][phelps]; ok {
			addRelated(section, lang, parent, phelps, name, text)
			return
		}
		if emitted[section] == nil {
			emitted[section] = map[string]map[string]bool{}
		}
		if emitted[section][lang] == nil {
			emitted[section][lang] = map[string]bool{}
		}
		if emitted[section][lang][phelps] {
			return
		}
		emitted[section][lang][phelps] = true
		if typeData[section] == nil {
			typeData[section] = map[string][]WritingEntry{}
		}
		fallbackOrder := len(typeData[section][lang]) + 1
		typeData[section][lang] = append(typeData[section][lang], WritingEntry{
			Phelps: phelps,
			Name:   name,
			Text:   text,
			Order:  writingEntryNumber(phelps, fallbackOrder),
			Label:  writingEntryLabel(phelps),
		})
	}
	// Synthetic 'orig' language for the writings sections too: a row joins
	// per joinsOrig (original language, or fa-labelled Arabic original).
	// This is where the full-tablet ar/fa originals live (the prayers
	// pipeline only covers type='prayer').
	origSet := loadOriginalLanguageSet()
	faArabic := loadFaArabicOrigBases(origSet)
	for _, row := range rows[1:] {
		if len(row) < 6 {
			continue
		}
		dbType, lang, phelps, name, text := row[0], row[1], row[2], row[3], row[4]
		_ = row[5] // source_id used for ORDER BY only
		addEntry(dbType, lang, phelps, name, text)
		if joinsOrig(origSet, faArabic, phelps, lang) {
			addEntry(dbType, "orig", phelps, name, text)
		}
	}

	// Second pass (re-enabled Go-side — see joop-zz9; the old SQL approach
	// was a cartesian-product trap): prayer-typed rows whose phelps (or base
	// code) belongs to a writing_collections entry join that collection's
	// section as fallback entries. Sections are resolved collection_key →
	// section key → db_type (e.g. esw→lawh, days→days_remembrance). addEntry
	// dedups per (section, lang, phelps), so properly typed rows keep
	// priority and fallbacks only fill gaps — collections prefer their own
	// writing type but never refuse a member that only exists as a prayer.
	{
		collOfPhelps := map[string][]string{} // collection-member phelps → db_types
		for _, row := range doltQuery(`SELECT DISTINCT collection_key, phelps FROM writing_collections WHERE phelps IS NOT NULL AND phelps <> ''`)[1:] {
			if len(row) < 2 {
				continue
			}
			if dbt, ok := sectionDBType[row[0]]; ok {
				collOfPhelps[row[1]] = append(collOfPhelps[row[1]], dbt)
			}
		}
		prayerRows := doltQuery(`
			SELECT language, phelps, COALESCE(name,''), text
			FROM writings
			WHERE type = 'prayer' AND phelps IS NOT NULL AND phelps <> ''
			ORDER BY CASE source WHEN 'bahaiprayers.net' THEN 0 ELSE 1 END, language, phelps
		`)
		fallbacks, related := 0, 0
		for _, row := range prayerRows[1:] {
			if len(row) < 4 {
				continue
			}
			lang, phelps, name, text := row[0], row[1], row[2], row[3]
			base := writingBaseCode(phelps)
			// Exact members are real collection entries and stay inline.
			for _, dbt := range collOfPhelps[phelps] {
				if emitted[dbt] == nil || emitted[dbt][lang] == nil || !emitted[dbt][lang][phelps] {
					fallbacks++
				}
				addEntry(dbt, lang, phelps, name, text)
				if joinsOrig(origSet, faArabic, phelps, lang) {
					addEntry(dbt, "orig", phelps, name, text)
				}
			}
			if len(collOfPhelps[phelps]) > 0 || phelps == base {
				continue
			}
			// Base-only match: a prayer *within* the tablet the collection
			// lists. Not an entry — link it out instead (joop: "accidentally
			// match part of the writing").
			for _, dbt := range collOfPhelps[base] {
				related++
				addRelated(dbt, lang, base, phelps, name, text)
				if joinsOrig(origSet, faArabic, phelps, lang) {
					addRelated(dbt, "orig", base, phelps, name, text)
				}
			}
		}
		log.Printf("  collection fallback pass: %d prayer-typed entries joined their collections, "+
			"%d base-only matches linked out; %d related-prayer rows total (incl. writing_related)",
			fallbacks, related, len(relSeen))
	}
	bookTitles := loadBookTitles()
	typeTitles := loadWritingTypeTitles()
	collectionMeta := loadCollectionMeta()
	invTitles := loadInventoryTitles()

	// Index type-title by db_type so we can clean names like "Days of Remembrance 9" → "".
	typeTitleByDBType := map[string]string{}
	for _, wt := range writingTypes {
		typeTitleByDBType[wt.DBType] = wt.Title
	}
	for dbType, byLang := range typeData {
		tt := typeTitleByDBType[dbType]
		for lang, entries := range byLang {
			for i := range entries {
				cleaned := cleanWritingName(entries[i].Name, tt)
				if cleaned == "" {
					// Fall back to the inventory title for the base PIN
					if t, ok := invTitles[entries[i].Phelps]; ok && t != "" {
						cleaned = t
					} else if t, ok := invTitles[writingBaseCode(entries[i].Phelps)]; ok && t != "" {
						cleaned = t
					}
				}
				typeData[dbType][lang][i].Name = cleaned
			}
		}
	}

	// Apply collection-derived metadata to entries.
	// Label is filled in only if not already set by the suffix heuristic
	// (writingEntryLabel — e.g. Íqán "1:1").
	// Chapter / ChapterOrder are always taken from collections when present.
	// Falls back to the base PIN match so multi-paragraph tablets in
	// compilation-style collections (e.g. SWB) inherit book-level metadata.
	for dbType, byLang := range typeData {
		for lang, entries := range byLang {
			for i := range entries {
				p := entries[i].Phelps
				meta, ok := collectionMeta[p]
				if !ok {
					if m, ok2 := collectionMeta[writingBaseCode(p)]; ok2 {
						meta = m
						ok = true
					}
				}
				if !ok {
					continue
				}
				if entries[i].Label == "" && meta.Label != "" {
					typeData[dbType][lang][i].Label = meta.Label
				}
				if meta.Chapter != "" {
					typeData[dbType][lang][i].Chapter = meta.Chapter
					typeData[dbType][lang][i].ChapterOrder = meta.ChapterOrder
				}
			}
		}
	}

	// Whole-book imports whose phelps codes carry the division (see CODES.md
	// "Book-unit code spaces"): derive chapter headings and entry labels from
	// the unit suffix. Chapter headings use the books' own header style
	// (الواحد الاول…), matching the original text the reader sees.
	vahidOrdinals := []string{"", "الاول", "الثانی", "الثالث", "الرابع", "الخامس",
		"السادس", "السابع", "الثامن", "التاسع", "العاشر", "الحادی عشر"}
	for dbType, byLang := range typeData {
		for lang, entries := range byLang {
			for i := range entries {
				p := entries[i].Phelps
				if len(p) != 11 {
					continue
				}
				switch dbType {
				case "bayan_persian": // BB00001VVBB: váḥid chapters, "V:B" labels
					v, errV := strconv.Atoi(p[7:9])
					b, errB := strconv.Atoi(p[9:11])
					if errV != nil || errB != nil {
						continue
					}
					if v == 0 {
						typeData[dbType][lang][i].Chapter = "مقدمه"
						typeData[dbType][lang][i].ChapterOrder = 1
					} else if v < len(vahidOrdinals) {
						typeData[dbType][lang][i].Chapter = "الواحد " + vahidOrdinals[v]
						typeData[dbType][lang][i].ChapterOrder = v + 1
						typeData[dbType][lang][i].Label = fmt.Sprintf("%d:%d", v, b)
					}
				case "bayan_arabic": // BB00020VV00: one entry per váḥid
					if v, err := strconv.Atoi(p[7:9]); err == nil && v >= 1 && v < len(vahidOrdinals) {
						typeData[dbType][lang][i].Label = strconv.Itoa(v)
					}
				case "qayyum_al_asma": // BB000020SSS: súrih number labels
					if s, err := strconv.Atoi(p[8:]); err == nil && s >= 1 {
						typeData[dbType][lang][i].Label = strconv.Itoa(s)
					}
				}
			}
		}
	}

	var writingsIndex []WritingType
	for _, wt := range writingTypes {
		langData := typeData[wt.DBType]
		if len(langData) == 0 {
			continue
		}

		// Create output directory
		outDir := filepath.Join(assetsDir, "writings", wt.Key)
		must(os.MkdirAll(outDir, 0755))

		var wlangs []WritingLang
		for lang, entries := range langData {
			name := langNames[lang]
			if name == "" {
				name = lang
			}

			// Group entries into books
			var books []WritingBook
			if wt.SingleBook {
				// All entries in one book
				books = []WritingBook{{
					Base:    "",
					Title:   wt.Title,
					Entries: entries,
				}}
			} else {
				// Fixed, localized book titles sourced from the i18n table
				// (key = "writings/<type>/<base>"). Missing translations fall
				// back to the English row.
				fixedTitle := func(base, lng string) string {
					if byLang, ok := bookTitles[base]; ok {
						if t, ok := byLang[lng]; ok {
							return t
						}
						if t, ok := byLang["en"]; ok {
							return t
						}
					}
					return ""
				}
				// Group by base Phelps code
				bookMap := map[string]*WritingBook{}
				var bookOrder []string
				for _, e := range entries {
					base := writingBaseCode(e.Phelps)
					if bk, ok := bookMap[base]; ok {
						bk.Entries = append(bk.Entries, e)
					} else {
						var title string
						if ft := fixedTitle(base, lang); ft != "" {
							title = ft
						} else if e.Name != "" {
							// Strip trailing section marker to get book title
							// "Persian Hidden Word 1" → "Persian Hidden Words"
							// "Epistle to the Son of the Wolf §1" → "Epistle to the Son of the Wolf"
							// "Lawḥ-i-Karmil (Tablet of Carmel)" → unchanged
							title = strings.TrimRight(e.Name, " 0123456789§¶")
							if title != e.Name && strings.HasSuffix(title, "Word") {
								title += "s" // pluralize: "Persian Hidden Word" → "Persian Hidden Words"
							}
						}
						// Final fall-back: inventory.Title for the base PIN
						if title == "" {
							if t, ok := invTitles[base]; ok && t != "" {
								title = t
							}
						}
						bookMap[base] = &WritingBook{
							Base:    base,
							Title:   title,
							Entries: []WritingEntry{e},
						}
						bookOrder = append(bookOrder, base)
					}
				}
				for _, base := range bookOrder {
					books = append(books, *bookMap[base])
				}
			}

			// Split paragraphs if requested (e.g. GPB: each chapter → book, each paragraph → entry)
			paraCount := 0
			if wt.SplitParas {
				for i := range books {
					var split []WritingEntry
					for _, e := range books[i].Entries {
						paras := strings.Split(e.Text, "\n\n")
						for _, p := range paras {
							p = strings.TrimSpace(p)
							if p == "" {
								continue
							}
							split = append(split, WritingEntry{
								Phelps: e.Phelps,
								Name:   "",
								Text:   "<p>" + p + "</p>",
								Order:  len(split) + 1,
							})
						}
					}
					books[i].Entries = split
					paraCount += len(split)
				}
			}

			// Attach related prayers (base-only collection matches). In a
			// multi-book section each list goes to the book that owns the
			// base; in a single-book section they all gather at the end,
			// where the parent title tells the reader which tablet they
			// came from. Codes already shown as entries are skipped.
			if rel := relatedIdx[wt.DBType][lang]; len(rel) > 0 {
				parentTitle := func(base string) string {
					if byLang, ok := bookTitles[base]; ok {
						if t, ok := byLang[lang]; ok && t != "" {
							return t
						}
						if t, ok := byLang["en"]; ok && t != "" {
							return t
						}
					}
					if t := invTitles[base]; t != "" {
						return t
					}
					// Last resort: name the parent by its code. An orphaned
					// related prayer (parent tablet absent in this language)
					// otherwise renders under an unrelated book heading with
					// nothing to say where it came from.
					return base
				}
				// A related item whose parent tablet has no book in this
				// language would otherwise vanish; collect those and hang
				// them off the last book so nothing is silently dropped.
				orphans := []RelatedPrayer{}
				if !wt.SingleBook {
					haveBook := map[string]bool{}
					for i := range books {
						haveBook[books[i].Base] = true
					}
					for base, v := range rel {
						if !haveBook[base] {
							orphans = append(orphans, v...)
						}
					}
				}
				for i := range books {
					var items []RelatedPrayer
					if wt.SingleBook {
						for _, v := range rel {
							items = append(items, v...)
						}
					} else {
						items = rel[books[i].Base]
						if i == len(books)-1 {
							items = append(append([]RelatedPrayer{}, items...), orphans...)
						}
					}
					var out []RelatedPrayer
					for _, it := range items {
						if emitted[wt.DBType] != nil && emitted[wt.DBType][lang] != nil &&
							emitted[wt.DBType][lang][it.Phelps] {
							continue
						}
						it.Title = parentTitle(it.Base)
						out = append(out, it)
					}
					sort.Slice(out, func(a, b int) bool { return out[a].Phelps < out[b].Phelps })
					books[i].Related = out
				}
			}

			entryCount := len(entries)
			if wt.SplitParas {
				entryCount = paraCount
			}
			// Localized writing-type title (falls back to wt.Title which is the en row).
			locTitle := ""
			if byLang, ok := typeTitles[wt.Key]; ok {
				if t, ok := byLang[lang]; ok && t != wt.Title {
					locTitle = t
				}
			}
			wlangs = append(wlangs, WritingLang{
				Code:  lang,
				Name:  name,
				Count: entryCount,
				RTL:   rtlLangs[lang],
				Title: locTitle,
			})
			wlf := WritingLangFile{Books: books}
			writeJSON(filepath.Join(outDir, lang+".json"), wlf)
			// Also write to static/ for client-side JS fetch (daily devotions page)
			staticWritDir := filepath.Join(staticDir, "writings", wt.Key)
			must(os.MkdirAll(staticWritDir, 0755))
			writeJSON(filepath.Join(staticWritDir, lang+".json"), wlf)
		}
		sort.Slice(wlangs, func(i, j int) bool { return wlangs[i].Name < wlangs[j].Name })

		writingsIndex = append(writingsIndex, WritingType{
			Key:          wt.Key,
			Title:        wt.Title,
			Author:       wt.Author,
			AuthorPrefix: wt.AuthorPrefix,
			ShowNames:    wt.ShowNames,
			SingleBook:   wt.SingleBook,
			Langs:        wlangs,
		})
		log.Printf("  %s: %d languages", wt.Key, len(wlangs))
	}

	writeJSON(filepath.Join(dataDir, "writings.json"), writingsIndex)
	writeJSON(filepath.Join(staticDir, "writings.json"), writingsIndex)
	log.Printf("  %d writing types total", len(writingsIndex))

	// Build reverse index: base phelps code → writing refs (deduped by type+lang)
	reverseIdx := map[string][]WritingRef{}
	for _, wt := range writingTypes {
		langData := typeData[wt.DBType]
		for lang, entries := range langData {
			// Collect unique base codes in this lang
			bases := map[string]bool{}
			for _, e := range entries {
				bases[writingBaseCode(e.Phelps)] = true
			}
			langName := langNames[lang]
			if langName == "" {
				langName = lang
			}
			ref := WritingRef{
				Type:     wt.Key,
				TypeName: wt.Title,
				Language: lang,
				LangName: langName,
			}
			for base := range bases {
				reverseIdx[base] = append(reverseIdx[base], ref)
			}
		}
	}
	return reverseIdx
}

// writingBaseCode extracts the book-level code from a writing phelps code.
// BH02324005 → BH02324, BH00386A01 → BH00386, BH00001042 → BH00001,
// BH00001G037 → BH00001, BH00113P01 → BH00113, UHR2024 → UHR2024
// Strategy: the base is always the first 7 chars IF char 8+ is a non-letter
// or a single letter followed by digits.
// writingEntryNumber returns the canonical entry number from the last three
// characters of a phelps code, which encodes the verse / paragraph / section
// number for multi-entry works:
//   - HW Arabic   BH00386A71 → "A71" → 71  (and A00 → 0 for the preamble)
//   - HW Persian  BH00113P83 → "P83" → 83  (P00 preamble, P83 conclusion)
//   - Aqdas       BH00001190 → "190" → 190
//   - Íqán        BH000022186 → "186" (paragraph within chapter)
//   - Gleanings   BH00001G166 → "G166" → 166
//
// Standalone 7-char prayer codes have no suffix and fall back to sequential
// position.
// writingEntryLabel returns a human-readable display label that may differ
// from the numeric Order. Currently used for Íqán to show "chapter:paragraph"
// (BH000021001 → "1:1"), otherwise returns empty so the UI falls back to Order.
func writingEntryLabel(pin string) string {
	// Íqán: BH00002 base, 11-char total, digit-only suffix of length 4 where
	// the first digit is the chapter and the rest is the paragraph.
	if len(pin) == 11 && strings.HasPrefix(pin, "BH00002") {
		suffix := pin[7:]
		allDigits := true
		for _, c := range suffix {
			if c < '0' || c > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			chapter := suffix[:1]
			para := strings.TrimLeft(suffix[1:], "0")
			if para == "" {
				para = "0"
			}
			return chapter + ":" + para
		}
	}
	// Generic paragraph-decomposed sub-codes: base PIN (7 chars) + 3 digits.
	// Used for Paris Talks, Call of the Divine Beloved, Summons, Tabernacle,
	// etc. Yields per-paragraph labels like "¶1, ¶2" so paragraphs don't all
	// inherit the parent's single collection display_label.
	if len(pin) == 10 {
		suffix := pin[7:]
		allDigits := true
		for _, c := range suffix {
			if c < '0' || c > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			para := strings.TrimLeft(suffix, "0")
			if para == "" {
				para = "0"
			}
			return "¶" + para
		}
	}
	return ""
}

func writingEntryNumber(pin string, fallback int) int {
	if len(pin) < 10 {
		return fallback
	}
	// Íqán uses 11-char chapter-prefixed codes that duplicate paragraph
	// numbers across chapters. Keep sequential Order; Label carries "ch:para".
	if len(pin) > 10 && pin[7] >= '0' && pin[7] <= '9' {
		return fallback
	}
	suffix := pin[len(pin)-3:]
	// Strip a single leading uppercase letter (A/P for HW, G for Gleanings, …)
	if suffix[0] >= 'A' && suffix[0] <= 'Z' {
		suffix = suffix[1:]
	}
	if suffix == "" {
		return fallback
	}
	for _, c := range suffix {
		if c < '0' || c > '9' {
			return fallback
		}
	}
	n, err := strconv.Atoi(suffix)
	if err != nil {
		return fallback
	}
	return n
}

// legacyBaseShape matches the Phelps base spelling that has an unpunctuated
// legacy form. Extension namespaces (SE/UH/C/W) do not.
var legacyBaseShape = regexp.MustCompile(`^[A-Z]{2}[0-9]{5}$`)

func writingBaseCode(pin string) string {
	// NOTE: despite the name this returns a DISPLAY GROUPING KEY, not a base
	// PIN — 9 chars for the subnumbered family so Memorials/Íqán render each
	// section as its own book anchor, and G-mnemonics stripped so all the
	// Gleanings passages of one tablet group together. Use phelpscode.BasePIN
	// when the actual work is wanted.
	//
	// Punctuated codes are folded back to the legacy shape first, so this
	// keeps returning identical keys either side of the code migration and
	// the site's book structure does not move. See scripts/phelpscode.
	if strings.Contains(pin, ":") {
		// Legacy() only round-trips bases of the Phelps shape [A-Z]{2}[0-9]{5}.
		// The extension namespaces (SEBKGPB, CBHGLEA, WESBANE) have no legacy
		// spelling at all, so folding them would produce a mangled key — e.g.
		// SEBKGPB:1 → "SEBKGPB001" → the 9-char subnumbered rule → "SEBKGPB00",
		// collapsing chapters 1–9 onto one anchor. Group those on the base.
		if !legacyBaseShape.MatchString(phelpscode.Parse(pin).Base) {
			return phelpscode.Parse(pin).Base
		}
		pin = phelpscode.Legacy(pin)
	}
	if len(pin) <= 7 {
		return pin
	}
	// Everything after position 7 is the suffix
	// If it starts with a letter (A, P, G, K, S, etc.) followed by digits → strip all
	// If it's all digits → strip all
	// This covers: A01 (HW Arabic), P01 (HW Persian), G037 (Gleanings), 001 (Aqdas/Iqan/Tablets)
	suffix := pin[7:]
	if len(suffix) > 0 {
		first := suffix[0]
		if first >= '0' && first <= '9' {
			// Subnumbered scheme: AB00002{MM}{PP} (Memorials, W&T) — base is
			// per-section so the site can render each section/memorial as its
			// own "book" anchor. 11-char digit-only suffix → keep first 9.
			// Íqán's 11-char codes follow the same rule (BH00002{P}{PPP}, with
			// 1-digit chapter + 3-digit paragraph; first 8 chars = chapter,
			// but we use 9-char convention uniformly for the digit-prefixed
			// subnumbered family — Íqán's per-chapter base then ends up being
			// "BH000022" / "BH000021" which is acceptable since Part-1 vs
			// Part-2 then anchor as different "books").
			//
			// 10-char digit-only suffix → still whole-work base (first 7).
			// This is the paragraph-decomposed pattern (Memorials before
			// rename, Paris Talks, Call, Tabernacle, Summons, etc.) where
			// each parent PIN already names one tablet.
			if len(suffix) >= 4 {
				// 11+ chars with digit-only suffix: subnumbered → 9-char base
				allDigits := true
				for _, c := range suffix {
					if c < '0' || c > '9' {
						allDigits = false
						break
					}
				}
				if allDigits {
					return pin[:9]
				}
			}
			return pin[:7]
		}
		if first >= 'A' && first <= 'Z' && len(suffix) > 1 {
			// Alpha prefix + rest → check if rest is digits
			rest := suffix[1:]
			allDigits := true
			for _, c := range rest {
				if c < '0' || c > '9' {
					allDigits = false
					break
				}
			}
			if allDigits {
				return pin[:7]
			}
		}
	}
	return pin
}

func doltQuery(query string) [][]string {
	cmd := exec.Command("dolt", "sql", "-q", query, "--result-format", "csv")
	cmd.Dir = *doltDir
	out, err := cmd.Output()
	if err != nil {
		log.Fatalf("dolt query failed: %v\nQuery: %s", err, query)
	}
	r := csv.NewReader(strings.NewReader(string(out)))
	r.LazyQuotes = true
	rows, err := r.ReadAll()
	if err != nil {
		log.Fatalf("csv parse: %v", err)
	}
	return rows
}

func queryLanguages() []Language {
	rows := doltQuery(`
		SELECT l.langcode, l.name, COUNT(DISTINCT w.phelps) as cnt
		FROM languages l
		LEFT JOIN writings w ON w.language = l.langcode
		    AND w.phelps IS NOT NULL AND w.phelps <> ''
		    AND (w.type IS NULL OR w.type = 'prayer')
		WHERE l.inlang = 'en'
		GROUP BY l.langcode, l.name
		HAVING cnt > 0
		ORDER BY l.name
	`)
	var out []Language
	for _, row := range rows[1:] {
		if len(row) < 3 {
			continue
		}
		cnt := 0
		fmt.Sscanf(row[2], "%d", &cnt)
		out = append(out, Language{
			Code:        row[0],
			Name:        row[1],
			PrayerCount: cnt,
			RTL:         rtlLangs[row[0]],
		})
	}
	return out
}

// queryAllPrayers fetches every prayer for every language in one SQL query
// and groups them by language, then by phelps within each language.
func queryAllPrayers() map[string][]Prayer {
	rows := doltQuery(`
		SELECT w.language, w.phelps, w.text, COALESCE(w.name,''), w.source, w.version, COALESCE(w.notes,''),
		       COALESCE(pbs.category_name,''),
		       COALESCE(pbs.category_order,0),
		       COALESCE(pbs.order_in_category,0),
		       COALESCE(pbs.source_language,'')
		FROM writings w
		LEFT JOIN prayer_book_structure pbs
		    ON pbs.source_id = w.source_id
		    AND pbs.phelps_code = w.phelps
		WHERE w.phelps IS NOT NULL AND w.phelps <> ''
		  AND (w.type IS NULL OR w.type = 'prayer')
		ORDER BY w.language,
		         CASE w.source WHEN 'bahaiprayers.net' THEN 0 ELSE 1 END,
		         COALESCE(pbs.category_order,9999),
		         COALESCE(pbs.order_in_category,9999),
		         w.phelps
	`)

	type rawRow struct {
		lang, phelps, text, name, source, version, notes string
		catName                                          string
		catOrd, ordInCat                                 int
		book                                             string
	}
	type group struct {
		primary rawRow
		alts    []PrayerSource
	}

	langGroups := map[string]map[string]*group{}
	langOrder := map[string][]string{}

	for _, row := range rows[1:] {
		if len(row) < 11 {
			continue
		}
		catOrd, ordInCat := 0, 0
		fmt.Sscanf(row[8], "%d", &catOrd)
		fmt.Sscanf(row[9], "%d", &ordInCat)
		r := rawRow{
			lang: row[0], phelps: row[1], text: row[2], name: row[3],
			source: row[4], version: row[5], notes: row[6],
			catName: row[7], catOrd: catOrd, ordInCat: ordInCat,
			book: row[10],
		}
		if langGroups[r.lang] == nil {
			langGroups[r.lang] = map[string]*group{}
		}
		if g, ok := langGroups[r.lang][r.phelps]; !ok {
			langGroups[r.lang][r.phelps] = &group{primary: r}
			langOrder[r.lang] = append(langOrder[r.lang], r.phelps)
		} else if r.source == "bahaiprayers.net" && g.primary.source != "bahaiprayers.net" {
			g.alts = append([]PrayerSource{{
				Source: g.primary.source, Version: g.primary.version,
				Text: g.primary.text, Notes: g.primary.notes,
			}}, g.alts...)
			g.primary = r
		} else if r.source != g.primary.source {
			alreadyHaveSource := false
			for _, a := range g.alts {
				if a.Source == r.source {
					alreadyHaveSource = true
					break
				}
			}
			if !alreadyHaveSource {
				g.alts = append(g.alts, PrayerSource{
					Source: r.source, Version: r.version, Text: r.text, Notes: r.notes,
				})
			}
		}
	}

	result := map[string][]Prayer{}
	for lang, order := range langOrder {
		prayers := make([]Prayer, 0, len(order))
		for _, phelps := range order {
			g := langGroups[lang][phelps]
			p := Prayer{
				Phelps:        phelps,
				Text:          g.primary.text,
				Name:          g.primary.name,
				Category:      g.primary.catName,
				CategoryOrder: g.primary.catOrd,
				OrderInCat:    g.primary.ordInCat,
				Source:        g.primary.source,
				Version:       g.primary.version,
				VersionB36:    uuidToBase36(g.primary.version),
				Notes:         g.primary.notes,
				Book:          g.primary.book,
			}
			if len(g.alts) > 0 {
				p.AltSources = g.alts
			}
			prayers = append(prayers, p)
		}
		result[lang] = prayers
	}
	return result
}

// prayerBookEntry holds one row from prayer_book_structure
type prayerBookEntry struct {
	bookCode string
	bookName string
	catName  string
	catOrder int
	ordInCat int
}

// queryAllBookCats loads the full prayer_book_structure table (~10K rows) plus
// prayerbook language names into memory, then builds per-language index maps in Go.
// Returns:
//   - pbIndex: phelps_code → []prayerBookEntry (all prayerbooks containing this code)
//   - bookNames: bookCode → display name
func loadPrayerBookStructure() (
	pbIndex map[string][]prayerBookEntry,
	bookNames map[string]string,
) {
	rows := doltQuery(`
		SELECT pbs.phelps_code, pbs.source_language, l.name,
		       pbs.category_name, pbs.category_order, pbs.order_in_category
		FROM prayer_book_structure pbs
		JOIN languages l ON l.langcode = pbs.source_language AND l.inlang = 'en'
		ORDER BY pbs.source_language, pbs.category_order, pbs.order_in_category
	`)

	pbIndex = map[string][]prayerBookEntry{}
	bookNames = map[string]string{}

	for _, row := range rows[1:] {
		if len(row) < 6 {
			continue
		}
		phelps, bookCode, bookName, catName := row[0], row[1], row[2], row[3]
		catOrd, ordInCat := 0, 0
		fmt.Sscanf(row[4], "%d", &catOrd)
		fmt.Sscanf(row[5], "%d", &ordInCat)
		pbIndex[phelps] = append(pbIndex[phelps], prayerBookEntry{
			bookCode: bookCode, bookName: bookName,
			catName: catName, catOrder: catOrd, ordInCat: ordInCat,
		})
		bookNames[bookCode] = bookName
	}
	return pbIndex, bookNames
}

// buildLangBookCats takes the in-memory pbIndex and this language's prayers,
// and returns:
//   - bookCats: phelps → bookCode → BookCat (every book that contains
//     any of this lang's phelps codes — used by the JS to show "in book X,
//     this prayer is in category Y")
//   - books: the picker list — every book that contains at least one of
//     this lang's phelps codes, sorted by name. The JS at runtime hides
//     books whose coverage of THIS PAGE's prayers is too low (filtering
//     here would have to repeat per-page logic the runtime already needs
//     for native-vs-fallback decisions; the original-language vs
//     coverage info is already in book_cats).
func buildLangBookCats(pbIndex map[string][]prayerBookEntry, prayers []Prayer) (
	bookCats map[string]map[string]BookCat,
	books []BookRef,
) {
	bookCats = map[string]map[string]BookCat{}
	bookNameMap := map[string]string{}

	for _, p := range prayers {
		if p.Phelps == "" {
			continue
		}
		entries, ok := pbIndex[p.Phelps]
		if !ok {
			continue
		}
		m := map[string]BookCat{}
		for _, e := range entries {
			if _, exists := m[e.bookCode]; !exists {
				m[e.bookCode] = BookCat{Category: e.catName, CatOrder: e.catOrder, OrderInCat: e.ordInCat}
			}
			bookNameMap[e.bookCode] = e.bookName
		}
		if len(m) > 0 {
			bookCats[p.Phelps] = m
		}
	}

	// Count entries per book from the PBS index. Each entry in pbIndex is
	// one (book, phelps) row, so this matches what /prayers/<book>/ shows.
	bookCounts := map[string]int{}
	for _, entries := range pbIndex {
		for _, e := range entries {
			bookCounts[e.bookCode]++
		}
	}
	for code, name := range bookNameMap {
		books = append(books, BookRef{Code: code, Name: name, Count: bookCounts[code]})
	}
	sort.Slice(books, func(i, j int) bool {
		return books[i].Name < books[j].Name
	})
	return bookCats, books
}

// loadLanguageGroups returns lang -> list of sibling lang codes from the
// language_groups table (Belgium, Pacific Oceania, etc.). Used as a
// closeness fallback when picking a default book — if a language has no
// own :bp book and isn't in any multilingual book, we'd rather show a
// linguistic neighbor's book than English.
func loadLanguageGroups() map[string][]string {
	rows := doltQuery(`
		SELECT m1.language, m2.language
		FROM language_group_members m1
		JOIN language_group_members m2 ON m2.group_id = m1.group_id AND m2.language <> m1.language
		ORDER BY m1.language, m2.display_order
	`)
	out := map[string][]string{}
	seen := map[string]map[string]bool{}
	for _, row := range rows[1:] {
		if len(row) < 2 {
			continue
		}
		lang, sibling := row[0], row[1]
		if seen[lang] == nil {
			seen[lang] = map[string]bool{}
		}
		if seen[lang][sibling] {
			continue
		}
		seen[lang][sibling] = true
		out[lang] = append(out[lang], sibling)
	}
	return out
}

// pickDefaultBook resolves the prayerbook to select on first load for `lang`.
// Fallback chain:
//  1. own-language :bp (e.g. "eo:bpnet" for Esperanto)
//  2. the most common book among the language's own prayers — this picks
//     mul-NA:bp for hz/kj/diu/naq, nai-CA:bp for First Nations languages,
//     etc., based on actual data rather than a hard-coded map
//  3. linguistically-near sibling's :bp via language_groups (e.g. tpi → fj:bp)
//  4. en:bpnet (universal fallback)
//  5. first available book in the picker
//  6. "" (no book; caller may hide the picker)
func pickDefaultBook(lang string, books []BookRef, prayers []Prayer, siblings map[string][]string) string {
	wantOwn := lang + ":bpnet"
	for _, b := range books {
		if b.Code == wantOwn {
			return wantOwn
		}
	}
	bookCounts := map[string]int{}
	for _, p := range prayers {
		if p.Book != "" {
			bookCounts[p.Book]++
		}
	}
	if len(bookCounts) > 0 {
		bestCode, bestCount := "", 0
		for code, cnt := range bookCounts {
			if cnt > bestCount || (cnt == bestCount && code < bestCode) {
				bestCode, bestCount = code, cnt
			}
		}
		if bestCode != "" {
			return bestCode
		}
	}
	// Linguistic neighbors: if this lang is in a language_group, try the
	// siblings' :bp books in display order before falling all the way to en.
	bookSet := map[string]bool{}
	for _, b := range books {
		bookSet[b.Code] = true
	}
	for _, sibling := range siblings[lang] {
		want := sibling + ":bpnet"
		if bookSet[want] {
			return want
		}
	}
	for _, b := range books {
		if b.Code == "en:bpnet" {
			return "en:bpnet"
		}
	}
	if len(books) > 0 {
		return books[0].Code
	}
	return ""
}

// queryAllBookCats is the public entry point: loads PBS once, then builds
// per-language maps using the already-collected allPrayers data.
// Also returns the global sorted list of all prayerbooks.
func queryAllBookCats(allPrayers map[string][]Prayer) (
	langBookCats map[string]map[string]map[string]BookCat,
	langBooks map[string][]BookRef,
	globalBooks []BookRef,
) {
	pbIndex, bookNames := loadPrayerBookStructure()

	// Count entries per book — one PBS row = one (book, phelps) entry.
	bookCounts := map[string]int{}
	for _, entries := range pbIndex {
		for _, e := range entries {
			bookCounts[e.bookCode]++
		}
	}

	// Build sorted global prayerbook list
	allCodes := make([]string, 0, len(bookNames))
	for code := range bookNames {
		allCodes = append(allCodes, code)
	}
	sort.Slice(allCodes, func(i, j int) bool {
		return bookNames[allCodes[i]] < bookNames[allCodes[j]]
	})
	globalBooks = make([]BookRef, 0, len(allCodes))
	for _, code := range allCodes {
		globalBooks = append(globalBooks, BookRef{Code: code, Name: bookNames[code], Count: bookCounts[code]})
	}

	langBookCats = map[string]map[string]map[string]BookCat{}
	langBooks = map[string][]BookRef{}

	for lang, prayers := range allPrayers {
		bc, bks := buildLangBookCats(pbIndex, prayers)
		if len(bc) > 0 {
			langBookCats[lang] = bc
		}
		// Always ensure the English prayerbook is available as an option,
		// even if none of this language's prayers have an English entry yet —
		// it's the universal cross-reference book.
		if enName, ok := bookNames["en:bpnet"]; ok {
			hasEn := false
			for _, b := range bks {
				if b.Code == "en:bpnet" {
					hasEn = true
					break
				}
			}
			if !hasEn {
				bks = append(bks, BookRef{Code: "en:bpnet", Name: enName})
				sort.Slice(bks, func(i, j int) bool { return bks[i].Name < bks[j].Name })
			}
		}
		if len(bks) > 0 {
			langBooks[lang] = bks
		}
	}
	return langBookCats, langBooks, globalBooks
}

func queryInventory() []InventoryEntry {
	rows := doltQuery(`SELECT PIN,
		COALESCE(Title,''),
		COALESCE(` + "`First line (translated)`" + `,''),
		COALESCE(` + "`First line (original)`" + `,''),
		COALESCE(CAST(Language AS CHAR),''),
		COALESCE(` + "`Word count`" + `,''),
		COALESCE(Subjects,''),
		COALESCE(Notes,''),
		COALESCE(prefix,'')
		FROM inventory ORDER BY PIN`)
	var out []InventoryEntry
	for _, row := range rows[1:] {
		if len(row) < 9 {
			continue
		}
		out = append(out, InventoryEntry{
			PIN:           row[0],
			Title:         row[1],
			FirstLine:     row[2],
			FirstLineOrig: row[3],
			Language:      row[4],
			WordCount:     row[5],
			Subjects:      row[6],
			Notes:         row[7],
			Prefix:        row[8],
		})
	}
	return out
}

// queryRefs returns the normalized source references (manuscripts, publications,
// translations, musical interpretations) from inventory_refs, keyed by PIN.
func queryRefs() map[string][]InvRef {
	rows := doltQuery("SELECT PIN, kind, code, COALESCE(`source`,''), COALESCE(locator,''), COALESCE(url,'') FROM inventory_refs ORDER BY PIN, kind, code")
	out := map[string][]InvRef{}
	for _, row := range rows[1:] {
		if len(row) < 6 {
			continue
		}
		out[row[0]] = append(out[row[0]], InvRef{
			Kind:    row[1],
			Code:    row[2],
			Source:  row[3],
			Locator: row[4],
			URL:     row[5],
		})
	}
	return out
}

// queryUncategorized returns inventory entries for codes not in the inventory table:
// TMP (unresolved), X-codes (XAB, XBH, XBB), UH/UHR (Universal House of Justice)
func queryUncategorized() []InventoryEntry {
	rows := doltQuery(`
		SELECT phelps, COALESCE(name,''), COALESCE(LEFT(text,120),''),
		       COALESCE(notes,''), COUNT(DISTINCT language) as lang_count
		FROM writings
		WHERE phelps IS NOT NULL AND phelps <> ''
		  AND (phelps LIKE 'TMP%' OR phelps LIKE 'X%' OR phelps LIKE 'UH%')
		GROUP BY phelps, name, LEFT(text,120), notes
		ORDER BY phelps
	`)
	var out []InventoryEntry
	for _, row := range rows[1:] {
		if len(row) < 5 {
			continue
		}
		// Determine prefix for categorization
		prefix := "TMP"
		pin := row[0]
		if strings.HasPrefix(pin, "XAB") {
			prefix = "XAB"
		} else if strings.HasPrefix(pin, "XBH") {
			prefix = "XBH"
		} else if strings.HasPrefix(pin, "XBB") {
			prefix = "XBB"
		} else if strings.HasPrefix(pin, "UHR") {
			prefix = "UHR"
		} else if strings.HasPrefix(pin, "UH") {
			prefix = "UH"
		}
		// Strip HTML from first line
		firstLine := row[2]
		firstLine = strings.ReplaceAll(firstLine, "<p>", "")
		firstLine = strings.ReplaceAll(firstLine, "</p>", "")
		firstLine = strings.ReplaceAll(firstLine, "<br>", " ")
		// Trim to first sentence
		if idx := strings.Index(firstLine, ". "); idx > 0 && idx < 100 {
			firstLine = firstLine[:idx+1]
		}
		out = append(out, InventoryEntry{
			PIN:       pin,
			Title:     row[1],
			FirstLine: firstLine,
			Notes:     row[3],
			Prefix:    prefix,
		})
	}
	return out
}

// ---- Documents index -------------------------------------------------------
//
// The writings menu/index is driven by the 31 i18n writings/<type> defs, but
// Dolt also holds writing_collections (compilations keyed position by
// position) and passage_alignment works that have no type def and therefore
// no page and no menu entry. The documents index merges all three sources
// into one grouped, searchable list (data/documents.json + static copy,
// following the writings.json pattern) so every landed document is reachable
// without growing the menu: the dropdown caps itself to the device and the
// remainder lives behind the /documents/ search link.
//
// Identity rules are unchanged: this only reads. Constituent codes link to
// the existing /phelps/<base>/ detail; NULL positions are shown as
// unidentified, never hidden (absence is meaning).

type Document struct {
	Key          string           `json:"key"`
	Title        string           `json:"title"`
	TitleDerived bool             `json:"title_derived,omitempty"` // humanized from key, no sourced title
	Author       string           `json:"author"`
	Group        string           `json:"group"` // BB BH AB SE UH W compilation
	Link         string           `json:"link"`
	HasTypeDef   bool             `json:"has_type_def,omitempty"`
	Positions    int              `json:"positions,omitempty"` // collection positions
	Coded        int              `json:"coded,omitempty"`     // positions with a code
	Blocks       int              `json:"blocks,omitempty"`    // alignment spine blocks
	Joined       int              `json:"joined,omitempty"`    // alignment blocks joined to a code
	Langs        []string         `json:"langs"`               // held-text languages, sorted
	IdentityOnly bool             `json:"identity_only,omitempty"`
	Constituents []DocConstituent `json:"constituents,omitempty"` // only when no type def page exists
}

type DocConstituent struct {
	Position int      `json:"position"`
	Code     string   `json:"code,omitempty"` // empty = unidentified position
	Title    string   `json:"title,omitempty"`
	Langs    []string `json:"langs,omitempty"`
}

// Raw inputs, kept separate from the queries so the merge is unit-testable.
type docCollectionRow struct {
	Key, Code, Title string
	Position         int
}
type docAlignmentWork struct {
	WorkKey string
	Blocks  int
	Joined  int
	Codes   []string // distinct joined codes
}

// Alignment work_keys and collection/type keys name the same work
// differently (directives_from_the_guardian vs directivesfromtheguardian,
// god_passes_by vs gpb). This alias map is display plumbing only; identity
// lives in the codes. Unknown work_keys become their own document.
var docWorkAliases = map[string]string{
	"a-codification-of-the-law-of-huququllah":                      "huquqcodif",
	"a-world-survey-the-bahai-faith-1844-1944":                     "worldsurvey",
	"additional-prayers-abdul-baha":                                "apab",
	"additional-prayers-bahaullah":                                 "apbh",
	"bahai_administration":                                         "bahaiadmin",
	"bahai_funds_and_contributions":                                "bahaifunds",
	"bahai_marriage_and_family_life":                               "marriagefamily",
	"bahai_meetings":                                               "bahaimeetings",
	"call-of-the-divine-beloved":                                   "call",
	"century_of_light":                                             "centuryoflight",
	"citadel_of_faith":                                             "citadelfaith",
	"compilation-on-bahai-education":                               "education",
	"conservation_of_the_earths_resources":                         "conservation",
	"consultation":                                                 "consultationkolstoe",
	"consultation_a_compilation":                                   "consultationcompilation",
	"dawn_of_a_new_day":                                            "dawnofanewday",
	"days-of-remembrance":                                          "days",
	"directives_from_the_guardian":                                 "directivesfromtheguardian",
	"epistle-to-the-son-of-the-wolf":                               "esw",
	"excellence_in_all_things":                                     "excellenceinallthings",
	"excerpts_from_the_writings_of_the_guardian_on_the_bahai_life": "guardianbahailife",
	"family_life":                                                  "familylife",
	"family_life_2008":                                             "familylife2008",
	"foundations-of-world-unity":                                   "foundationsworldunity",
	"fire_and_light":                                               "fireandlight",
	"framework_for_action":                                         "frameworkaction",
	"gems-of-divine-mysteries":                                     "gems",
	"god_passes_by":                                                "gpb",
	"high_endeavours":                                              "highendeavours",
	"issues_related_to_the_study_of_the_bahai_faith":               "issuesstudy",
	"japan-will-turn-ablaze":                                       "jwta",
	"kitab-i-aqdas":                                                "aqdas",
	"kitab-i-iqan":                                                 "iqan",
	"letters_australia_new_zealand":                                "lanz",
	"light-of-the-world":                                           "light",
	"living_the_life":                                              "livingthelife",
	"muhj_1963_1986":                                               "muhj6386",
	"paris-talks":                                                  "paristalks",
	"prayers-and-meditations":                                      "pm",
	"proclamation-of-bahaullah":                                    "proclamation",
	"qayyumul-asma":                                                "qayyum_al_asma",
	"secret-of-divine-civilization":                                "sdc",
	"selections-abdul-baha":                                        "swab",
	"selections-writings-of-the-bab":                               "swb",
	"some-answered-questions":                                      "saq",
	"summons-of-the-lord-of-hosts":                                 "summons",
	"tabernacle-of-unity":                                          "tabernacle",
	"tablets-of-abdul-baha-abbas":                                  "tababbas",
	"tablets-of-bahaullah":                                         "tablets",
	"tablets-of-the-divine-plan":                                   "divineplan",
	"tablets-to-the-hague":                                         "hague",
	"travelers-narrative":                                          "tn",
	"twelve-table-talks":                                           "twelvetalks",
	"uhj_msg_20020401_001":                                         "uhj20020401",
	"will-and-testament-abdul-baha":                                "wt",
	"abdul_baha_in_london":                                         "london",
	"additional-tablets-bahaullah":                                 "additionaltablets",
	"additional_tablets_extracts_talks_abdul_baha":                 "additionaltabletsextractstalks",
	"advent_of_divine_justice":                                     "adventdivinejustice",
	"aqdas_place_in_bahai_literature":                              "aqdasplace",
	"bahai_prayers_a_selection_of_prayers_revealed_by_bahaulla_b93e9c": "bahaiprayersselection",
	"bahai_prayers_and_tablets_for_children":                           "prayerstabletschildren",
	"bahai_world_faith_abdul_baha":                                     "bahaiworldfaith",
	"bahaullah_and_the_new_era":                                        "newera",
	"christs_promise_fulfilled":                                        "christspromise",
	"give_me_thy_grace_to_serve_thy_loved_ones":                        "givemethygrace",
	"huququllah_right_of_god":                                          "huquqright",
	"importance_obligatory_prayer_fasting":                             "obligprayerfasting",
	"institution_of_the_counsellors":                                   "institutioncounsellors",
	"light_of_divine_guidance_vol1":                                    "lightdivineguidance1",
	"light_of_divine_guidance_vol2":                                    "lightdivineguidance2",
	"messages_to_canada":                                               "messagescanada",
	"messages_to_the_antipodes":                                        "antipodes",
	"messages_to_the_bahai_world":                                      "messagesbahaiworld",
	"muhj_1986_2001":                                                   "muhj8601",
	"muhj_2001_2022":                                                   "muhj0122",
	"music":                                                            "musiccompilation",
	"political_non_involvement_and_obedience_to_government":            "politicalnoninvolvement",
	"prayer_and_devotional_life":                                       "prayerdevotionallife",
	"preserving_bahai_marriages":                                       "preservingmarriages",
	"promise_of_world_peace":                                           "promiseworldpeace",
	"promised_day_is_come":                                             "promiseddaycome",
	"promulgation_of_universal_peace":                                  "pup",
	"prosperity_of_humankind":                                          "prosperity",
	"ridvan_messages":                                                  "ridvan",
	"the_bahai_faith_1844_1950":                                        "bahaifaith18441950",
	"the_challenging_requirements_of_the_present_hour":                 "challengingrequirements",
	"the_compilation_of_compilations_vol_1":                            "compilationofcompilations1",
	"the_covenant_and_administration":                                  "covenantadmin",
	"the_dawn_breakers":                                                "dawnbreakers",
	"the_faith_of_bahaullah":                                           "faithbahaullah",
	"the_five_year_plan_2001_2006_summary":                             "fyp0106summary",
	"the_five_year_plan_2006_2011_messages":                            "fyp0611messages",
	"the_five_year_plan_2011_2016_summary":                             "fyp1116summary",
	"the_four_year_plan_1996_2000_messages":                            "fouryearplan",
	"the_importance_of_prayer_meditation_and_the_devotional_attitude":  "prayermeditation",
	"the_institution_of_the_mashriqul_adhkar":                          "mashriquladhkar",
	"the_local_spiritual_assembly":                                     "localspiritualassembly",
	"the_national_spiritual_assembly":                                  "nationalspiritualassembly",
	"the_pattern_of_bahai_life":                                        "patternbahailife",
	"the_power_of_divine_assistance":                                   "powerdivineassistance",
	"the_significance_of_the_formative_age_of_our_faith":               "significanceformativeage",
	"the_straight_path":                                                "straightpath",
	"the_throne_of_the_inner_temple":                                   "throneinnertemple",
	"the_worlds_of_god":                                                "worldsofgod",
	"this_decisive_hour":                                               "decisivehour",
	"to_set_the_world_in_order_building_and_preserving_strong_22e4b3":  "setworldorder",
	"to_the_peoples_of_the_world":                                      "peoplesworld",
	"turning_point_for_all_nations":                                    "turningnations",
	"women_compilation":                                                "women",
	"world_order_of_bahaullah":                                         "worldorderbahaullah",
}

// Sourced display titles for collection keys that have no i18n type def.
// Anything not listed here (and without a type def) gets a humanized key,
// flagged title_derived so the gap stays visible in the data.
var docTitles = map[string]string{
	"additional-tablets-bahaullah":   "Additional Tablets and Extracts from Tablets Revealed by Bahá'u'lláh",
	"arohanui":                       "Arohanui",
	"bahaiadmin":                     "Bahá'í Administration",
	"bahaifunds":                     "Bahá'í Funds and Contributions",
	"bahaimeetings":                  "Bahá'í Meetings",
	"centuryoflight":                 "Century of Light",
	"citadelfaith":                   "Citadel of Faith",
	"conservation":                   "Conservation of the Earth's Resources",
	"consultationcompilation":        "Consultation: A Compilation",
	"consultationkolstoe":            "Consultation (Kolstoe)",
	"dawnofanewday":                  "Dawn of a New Day",
	"directivesfromtheguardian":      "Directives from the Guardian",
	"divorce":                        "Divorce",
	"education":                      "Compilation on Bahá'í Education",
	"excellenceinallthings":          "Excellence in All Things",
	"familylife":                     "Family Life",
	"familylife2008":                 "Family Life (2008)",
	"fireandlight":                   "Fire and Light",
	"foundationsworldunity":          "Foundations of World Unity",
	"frameworkaction":                "Framework for Action",
	"guardianbahailife":              "Excerpts from the Writings of the Guardian on the Bahá'í Life",
	"hague":                          "Tablets to The Hague",
	"highendeavours":                 "High Endeavours: Messages to Alaska",
	"huquqcodif":                     "Codification of the Law of Ḥuqúqu'lláh",
	"issuesstudy":                    "Issues Related to the Study of the Bahá'í Faith",
	"lanz":                           "Letters from the Guardian to Australia and New Zealand",
	"livingthelife":                  "Living the Life",
	"muhj6386":                       "Messages from the Universal House of Justice 1963–1986",
	"jwta":                           "Japan Will Turn Ablaze",
	"marriagefamily":                 "Bahá'í Marriage and Family Life",
	"proclamation":                   "Proclamation of Bahá'u'lláh",
	"tababbas":                       "Tablets of 'Abdu'l-Bahá 'Abbás",
	"tablet-to-dr-auguste-forel":     "Tablet to Dr Auguste Forel",
	"twelvetalks":                    "Twelve Table Talks",
	"uhj20020401":                    "Letter to the World's Religious Leaders (2002)",
	"worldsurvey":                    "A World Survey: The Bahá'í Faith 1844–1944",
	"additionaltablets":              "Additional Tablets and Extracts from Tablets Revealed by Bahá'u'lláh",
	"additionaltabletsextractstalks": "Additional Tablets, Extracts and Talks of ‘Abdu’l-Bahá",
	"adventdivinejustice":            "The Advent of Divine Justice",
	"americasspiritualmission":       "America's Spiritual Mission",
	"antipodes":                      "Messages to the Antipodes",
	"aqdasplace":                     "The Kitáb-i-Aqdas: Its Place in Bahá'í Literature",
	"bahaifaith18441950":             "The Bahá'í Faith 1844–1950",
	"bahaiprayersselection":          "Bahá'í Prayers: A Selection",
	"bahaiworldfaith":                "Bahá'í World Faith",
	"bahiyyihkhanum":                 "Bahíyyih Khánum",
	"challengingrequirements":        "The Challenging Requirements of the Present Hour",
	"christspromise":                 "Christ's Promise Fulfilled",
	"compilationofcompilations1":     "Compilation of Compilations, vol. 1",
	"covenantadmin":                  "The Covenant and Administration",
	"decisivehour":                   "This Decisive Hour",
	"faithbahaullah":                 "The Faith of Bahá'u'lláh",
	"fouryearplan":                   "Four Year Plan 1996–2000: Messages",
	"fyp0106summary":                 "Five Year Plan 2001–2006: Summary",
	"fyp0611messages":                "Five Year Plan 2006–2011: Messages",
	"fyp1116summary":                 "Five Year Plan 2011–2016: Summary",
	"givemethygrace":                 "Give Me Thy Grace to Serve Thy Loved Ones",
	"huquqright":                     "Ḥuqúqu'lláh — The Right of God",
	"institutioncounsellors":         "The Institution of the Counsellors",
	"lightdivineguidance1":           "Light of Divine Guidance, vol. 1",
	"lightdivineguidance2":           "Light of Divine Guidance, vol. 2",
	"lightsofguidance":               "Lights of Guidance",
	"localspiritualassembly":         "The Local Spiritual Assembly",
	"london":                         "‘Abdu’l-Bahá in London",
	"mashriquladhkar":                "The Institution of the Mashriqul-Adhkár",
	"messagesbahaiworld":             "Messages to the Bahá'í World",
	"messagescanada":                 "Messages to Canada",
	"muhj0122":                       "Messages from the Universal House of Justice 2001–2022",
	"muhj8601":                       "Messages from the Universal House of Justice 1986–2001",
	"musiccompilation":               "Music",
	"nationalspiritualassembly":      "The National Spiritual Assembly",
	"newera":                         "Bahá'u'lláh and the New Era",
	"obligprayerfasting":             "The Importance of Obligatory Prayer and Fasting",
	"onecommonfaith":                 "One Common Faith",
	"patternbahailife":               "The Pattern of Bahá'í Life",
	"peace":                          "Peace",
	"peaceadivinecreation":           "Peace: A Divine Creation",
	"peoplesworld":                   "To the Peoples of the World",
	"politicalnoninvolvement":        "Political Non-Involvement and Obedience to Government",
	"powerdivineassistance":          "The Power of Divine Assistance",
	"prayerdevotionallife":           "Prayer and Devotional Life",
	"prayermeditation":               "The Importance of Prayer, Meditation and the Devotional Attitude",
	"prayerstabletschildren":         "Bahá'í Prayers and Tablets for Children",
	"preservingmarriages":            "Preserving Bahá'í Marriages",
	"promiseddaycome":                "The Promised Day Is Come",
	"promiseworldpeace":              "The Promise of World Peace",
	"prosperity":                     "The Prosperity of Humankind",
	"pup":                            "The Promulgation of Universal Peace",
	"ridvan":                         "Riḍván Messages",
	"scholarship":                    "Scholarship",
	"setworldorder":                  "To Set the World in Order",
	"sevenyearplan":                  "Seven Year Plan",
	"significanceformativeage":       "The Significance of the Formative Age of Our Faith",
	"socialaction":                   "Social Action",
	"straightpath":                   "The Straight Path",
	"thecovenant":                    "The Covenant",
	"throneinnertemple":              "The Throne of the Inner Temple",
	"traininginstitutes":             "Training Institutes",
	"trustworthiness":                "Trustworthiness",
	"turningnations":                 "Turning Point for All Nations",
	"turningpoint":                   "Turning Point",
	"unfoldingdestiny":               "Unfolding Destiny",
	"unrestrainedasthewind":          "Unrestrained as the Wind",
	"visitingbahaiholyplaces":        "Visiting Bahá'í Holy Places",
	"wellspringofguidance":           "Wellspring of Guidance",
	"whatitmeanstobeabahaiyouth":     "What It Means to Be a Bahá'í Youth",
	"women":                          "Women",
	"worldorderbahaullah":            "The World Order of Bahá'u'lláh",
	"worldsofgod":                    "The Worlds of God",
}

// Sourced author/group overrides for works whose author is known but
// whose constituents are uncoded (or excerpt-coded across authors), so
// majority-code inference would misfile them as compilations. Evidence:
// bahai.chat works list author + cycle state.md. Mixed-author
// compilations (jwta, marriagefamily, conservation,
// consultationcompilation, divorce, familylife2008, give_me_thy_grace)
// deliberately have no entry and stay compilations.
var docGroupOverrides = map[string]string{
	"tababbas":                     "AB", // Tablets of 'Abdu'l-Bahá 'Abbás; 793 constituents NULL
	"additional-tablets-bahaullah": "BH", // revealed by Bahá'u'lláh, spine-only
	"foundationsworldunity":        "AB", // 'Abdu'l-Bahá talks (PUP constituents)
	"worldsurvey":                  "SE", // Shoghi Effendi, 1944
	"bahaifunds":                   "SE", // extracts all Shoghi Effendi letters 1923-1957
	"consultationkolstoe":          "W",  // John E. Kolstoe, authored book
}

var docGroupAuthors = map[string]string{
	"BB":          "The Báb",
	"BH":          "Bahá'u'lláh",
	"AB":          "'Abdu'l-Bahá",
	"SE":          "Shoghi Effendi",
	"UH":          "Universal House of Justice",
	"W":           "Other authors",
	"compilation": "Compilations",
}

var docGroupOrder = map[string]int{"BB": 0, "BH": 1, "AB": 2, "SE": 3, "UH": 4, "W": 5, "compilation": 6}

// humanizeDocKey turns a machine key into a readable fallback title.
func humanizeDocKey(key string) string {
	words := strings.FieldsFunc(key, func(r rune) bool { return r == '-' || r == '_' })
	for i, w := range words {
		if w == "" {
			continue
		}
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

// cleanConstituentTitle strips bracketed process notes (minting provenance
// recorded in writing_collections.title) from reader-facing titles.
func cleanConstituentTitle(t string) string {
	var b strings.Builder
	depth := 0
	for _, r := range t {
		switch r {
		case '[':
			depth++
		case ']':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				b.WriteRune(r)
			}
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// docCodeGroup maps a constituent code to its author group, or "" when the
// code carries no author assertion (XX editorial, XT X-terminal, TMP).
func docCodeGroup(code string) string {
	if len(code) >= 2 {
		switch code[:2] {
		case "BB", "BH", "AB", "SE", "UH":
			return code[:2]
		}
	}
	if strings.HasPrefix(code, "W") && len(code) == 7 {
		return "W"
	}
	return ""
}

// inferDocGroup: a clear majority (>=60% of author-asserting codes) names
// the group; mixed compilations stay compilations rather than claiming an
// author the constituents do not support.
func inferDocGroup(codes []string) string {
	counts := map[string]int{}
	total := 0
	for _, c := range codes {
		if g := docCodeGroup(c); g != "" {
			counts[g]++
			total++
		}
	}
	if total == 0 {
		return "compilation"
	}
	best, bestN := "", 0
	for g, n := range counts {
		if n > bestN {
			best, bestN = g, n
		}
	}
	if bestN*5 >= total*3 {
		return best
	}
	return "compilation"
}

// buildDocuments merges collections + type defs + alignment works.
// heldLangs maps base code (first 7 chars) to held writings languages;
// typeLangs maps writings type (db_type) to held languages, for type-def
// documents that have no collection.
func buildDocuments(colls []docCollectionRow, types []WritingTypeDef, works []docAlignmentWork,
	heldLangs map[string][]string, typeLangs map[string][]string) []Document {

	docs := map[string]*Document{}
	get := func(key string) *Document {
		d, ok := docs[key]
		if !ok {
			d = &Document{Key: key, Langs: []string{}}
			docs[key] = d
		}
		return d
	}

	// Type defs first: they carry sourced title/author and the reader page.
	typeByKey := map[string]WritingTypeDef{}
	for _, wt := range types {
		typeByKey[wt.Key] = wt
		d := get(wt.Key)
		d.Title = wt.Title
		d.Author = wt.Author
		d.Group = wt.AuthorPrefix
		d.HasTypeDef = true
		d.Link = "/writings/" + wt.Key + "/"
		if langs := typeLangs[wt.DBType]; len(langs) > 0 {
			d.Langs = append(d.Langs, langs...)
		}
	}

	// Collections: positions, coded count, constituents, held languages.
	collCodes := map[string][]string{}
	for _, r := range colls {
		d := get(r.Key)
		d.Positions++
		if r.Code != "" {
			d.Coded++
			collCodes[r.Key] = append(collCodes[r.Key], r.Code)
		}
		d.Constituents = append(d.Constituents, DocConstituent{
			Position: r.Position,
			Code:     r.Code,
			Title:    cleanConstituentTitle(r.Title),
		})
	}

	// Alignment works merge onto their canonical document. Resolution:
	// explicit alias, then uhj_msg_<date>_<n> -> uhj<date> collection,
	// then separator-insensitive match against an existing document key
	// (lights_of_guidance = lightsofguidance). Without the last two the
	// same work showed twice in the index (live, 2026-12-25).
	normKey := func(s string) string {
		var b strings.Builder
		for _, r := range strings.ToLower(s) {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	byNorm := map[string]string{}
	for k := range docs {
		if _, dup := byNorm[normKey(k)]; !dup {
			byNorm[normKey(k)] = k
		}
	}
	uhjMsg := regexp.MustCompile(`^uhj_msg_(\d{8})_\d+$`)
	workCodes := map[string][]string{}
	for _, w := range works {
		key := w.WorkKey
		if alias, ok := docWorkAliases[key]; ok {
			key = alias
		} else if m := uhjMsg.FindStringSubmatch(key); m != nil {
			if _, ok := docs["uhj"+m[1]]; ok {
				key = "uhj" + m[1]
			}
		} else if canon, ok := byNorm[normKey(key)]; ok {
			key = canon
		}
		d := get(key)
		d.Blocks += w.Blocks
		d.Joined += w.Joined
		workCodes[key] = append(workCodes[key], w.Codes...)
	}

	out := make([]Document, 0, len(docs))
	for _, d := range docs {
		codes := append(append([]string{}, collCodes[d.Key]...), workCodes[d.Key]...)
		if d.Group == "" {
			if g, ok := docGroupOverrides[d.Key]; ok {
				d.Group = g
			} else {
				d.Group = inferDocGroup(codes)
			}
		}
		if d.Author == "" {
			d.Author = docGroupAuthors[d.Group]
		}
		if d.Title == "" {
			if t, ok := docTitles[d.Key]; ok {
				d.Title = t
			} else if m := regexp.MustCompile(`^uhj(?:_msg_)?(\d{4})(\d{2})(\d{2})(?:_\d+)?$`).FindStringSubmatch(d.Key); m != nil {
				months := []string{"", "January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}
				day, _ := strconv.Atoi(m[3])
				mon, _ := strconv.Atoi(m[2])
				if mon >= 1 && mon <= 12 {
					d.Title = fmt.Sprintf("UHJ letter, %d %s %s", day, months[mon], m[1])
				} else {
					d.Title = humanizeDocKey(d.Key)
					d.TitleDerived = true
				}
			} else {
				d.Title = humanizeDocKey(d.Key)
				d.TitleDerived = true
			}
		}
		if d.Link == "" {
			d.Link = "/documents/" + d.Key + "/"
		}
		// Held languages from constituent bases, union with type langs.
		langSet := map[string]bool{}
		for _, l := range d.Langs {
			langSet[l] = true
		}
		baseSeen := map[string]bool{}
		for _, c := range codes {
			if len(c) < 7 || baseSeen[c[:7]] {
				continue
			}
			baseSeen[c[:7]] = true
			for _, l := range heldLangs[c[:7]] {
				langSet[l] = true
			}
		}
		d.Langs = d.Langs[:0]
		for l := range langSet {
			d.Langs = append(d.Langs, l)
		}
		sort.Strings(d.Langs)
		d.IdentityOnly = len(d.Langs) == 0
		// Constituents only where no reader page exists; type-def works
		// already render their contents. Alignment-only documents get
		// their joined codes as constituents so the page is not empty.
		if d.HasTypeDef {
			d.Constituents = nil
		} else {
			if len(d.Constituents) == 0 && len(workCodes[d.Key]) > 0 {
				seen := map[string]bool{}
				pos := 0
				for _, c := range workCodes[d.Key] {
					if seen[c] {
						continue
					}
					seen[c] = true
					pos++
					d.Constituents = append(d.Constituents, DocConstituent{Position: pos, Code: c})
				}
			}
			sort.Slice(d.Constituents, func(i, j int) bool {
				return d.Constituents[i].Position < d.Constituents[j].Position
			})
			for i := range d.Constituents {
				c := d.Constituents[i].Code
				if len(c) >= 7 {
					if langs := heldLangs[c[:7]]; len(langs) > 0 {
						d.Constituents[i].Langs = append([]string{}, langs...)
						sort.Strings(d.Constituents[i].Langs)
					}
				}
			}
		}
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool {
		gi, gj := docGroupOrder[out[i].Group], docGroupOrder[out[j].Group]
		if gi != gj {
			return gi < gj
		}
		return out[i].Title < out[j].Title
	})
	return out
}

func generateDocuments(dataDir, staticDir string) {
	log.Println("→ documents index...")
	var colls []docCollectionRow
	for _, row := range doltQuery(`
		SELECT collection_key, position, COALESCE(phelps,''), COALESCE(title,'')
		FROM writing_collections ORDER BY collection_key, position`)[1:] {
		if len(row) < 4 {
			continue
		}
		pos, _ := strconv.Atoi(row[1])
		colls = append(colls, docCollectionRow{Key: row[0], Position: pos, Code: row[2], Title: row[3]})
	}

	worksByKey := map[string]*docAlignmentWork{}
	var workOrder []string
	for _, row := range doltQuery(`
		SELECT work_key, COUNT(*), SUM(phelps IS NOT NULL AND phelps <> '')
		FROM passage_alignment GROUP BY work_key`)[1:] {
		if len(row) < 3 {
			continue
		}
		blocks, _ := strconv.Atoi(row[1])
		joined, _ := strconv.Atoi(row[2])
		worksByKey[row[0]] = &docAlignmentWork{WorkKey: row[0], Blocks: blocks, Joined: joined}
		workOrder = append(workOrder, row[0])
	}
	for _, row := range doltQuery(`
		SELECT DISTINCT work_key, phelps FROM passage_alignment
		WHERE phelps IS NOT NULL AND phelps <> '' ORDER BY work_key, phelps`)[1:] {
		if len(row) < 2 {
			continue
		}
		if w, ok := worksByKey[row[0]]; ok {
			w.Codes = append(w.Codes, row[1])
		}
	}
	var works []docAlignmentWork
	for _, k := range workOrder {
		works = append(works, *worksByKey[k])
	}

	heldLangs := map[string][]string{}
	for _, row := range doltQuery(`
		SELECT DISTINCT LEFT(w.phelps,7), w.language FROM writings w
		WHERE LEFT(w.phelps,7) IN (
			SELECT LEFT(phelps,7) FROM writing_collections WHERE phelps IS NOT NULL
			UNION
			SELECT LEFT(phelps,7) FROM passage_alignment WHERE phelps IS NOT NULL
		) ORDER BY 1, 2`)[1:] {
		if len(row) < 2 {
			continue
		}
		heldLangs[row[0]] = append(heldLangs[row[0]], row[1])
	}

	typeLangs := map[string][]string{}
	for _, row := range doltQuery(`
		SELECT DISTINCT type, language FROM writings
		WHERE type IS NOT NULL AND type <> '' ORDER BY 1, 2`)[1:] {
		if len(row) < 2 {
			continue
		}
		typeLangs[row[0]] = append(typeLangs[row[0]], row[1])
	}

	docs := buildDocuments(colls, loadWritingTypes(), works, heldLangs, typeLangs)
	writeJSON(filepath.Join(dataDir, "documents.json"), docs)
	writeJSON(filepath.Join(staticDir, "documents.json"), docs)
	identityOnly := 0
	for _, d := range docs {
		if d.IdentityOnly {
			identityOnly++
		}
	}
	log.Printf("  %d documents (%d identity-only)", len(docs), identityOnly)
	generateReadingViews(staticDir, docs)
}

// ---- Reading view ----------------------------------------------------------
//
// Every document deserves a reading view (Joop, 2026-12-26): spine blocks
// in order, joined blocks show held English text with their code, striped
// (NULL) blocks show as labelled placeholders — the coding made legible,
// gaps included. Identity-only documents read as their constituents.
// Held text only: never spine-preview text, never invented text; a joined
// block whose text is not held keeps its code and says so in the template.
//
// Order note: passage_alignment carries no spine ordinal in Dolt, so
// blocks order by section, then numeric block suffix (p/par/entry), then
// anchor. Within a section that is paragraph order; section order is
// alphabetical until Dolt gains a work_sequence column.

type readingBlock struct {
	BlockID string
	Code    string // empty = striped
}

type ReadingEntry struct {
	Section    string `json:"section,omitempty"`
	Code       string `json:"code,omitempty"`
	Title      string `json:"title,omitempty"`
	Blocks     int    `json:"blocks"`
	FirstBlock string `json:"first_block,omitempty"`
	LastBlock  string `json:"last_block,omitempty"`
	Striped    bool   `json:"striped,omitempty"`
	Text       string `json:"text,omitempty"` // held en text; empty = not held
}

type ReadingView struct {
	Key     string         `json:"key"`
	Title   string         `json:"title"`
	Entries []ReadingEntry `json:"entries"`
}

func readingSection(blockID string) string {
	parts := strings.Split(blockID, ":")
	if len(parts) >= 4 {
		return parts[1]
	}
	return ""
}

func readingBlockLess(a, b string) bool {
	sa, sb := readingSection(a), readingSection(b)
	if sa != sb {
		return sa < sb
	}
	pa, pb := strings.Split(a, ":"), strings.Split(b, ":")
	na, ea := strconv.ParseFloat(pa[len(pa)-1], 64)
	nb, eb := strconv.ParseFloat(pb[len(pb)-1], 64)
	if ea == nil && eb == nil && na != nb {
		return na < nb
	}
	return a < b
}

// buildReadingEntries groups consecutive same-code (or striped) blocks in
// one section into one entry; held text shows once per entry, not per block.
func buildReadingEntries(blocks []readingBlock, texts map[string]string) []ReadingEntry {
	sorted := append([]readingBlock{}, blocks...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return readingBlockLess(sorted[i].BlockID, sorted[j].BlockID)
	})
	var entries []ReadingEntry
	for _, b := range sorted {
		sec := readingSection(b.BlockID)
		if n := len(entries); n > 0 && entries[n-1].Section == sec && entries[n-1].Code == b.Code {
			entries[n-1].Blocks++
			entries[n-1].LastBlock = b.BlockID
			continue
		}
		entries = append(entries, ReadingEntry{
			Section: sec, Code: b.Code, Blocks: 1,
			FirstBlock: b.BlockID, LastBlock: b.BlockID,
			Striped: b.Code == "", Text: texts[b.Code],
		})
	}
	return entries
}

// buildReadingViews: one view per document. Alignment blocks win; else
// constituents in position order; else one explicit identity placeholder
// so no document renders empty.
func buildReadingViews(docs []Document, blocksByDoc map[string][]readingBlock,
	texts map[string]string) map[string]ReadingView {
	views := map[string]ReadingView{}
	for _, d := range docs {
		v := ReadingView{Key: d.Key, Title: d.Title}
		if blocks := blocksByDoc[d.Key]; len(blocks) > 0 {
			v.Entries = buildReadingEntries(blocks, texts)
		} else if len(d.Constituents) > 0 {
			for _, c := range d.Constituents {
				v.Entries = append(v.Entries, ReadingEntry{
					Code: c.Code, Title: c.Title, Blocks: 1,
					Striped: c.Code == "", Text: texts[c.Code],
				})
			}
		} else {
			v.Entries = []ReadingEntry{{Blocks: 1, Striped: true,
				Title: "Catalogued; identification still in progress"}}
		}
		views[d.Key] = v
	}
	return views
}

func generateReadingViews(staticDir string, docs []Document) {
	log.Println("→ reading views (every document)...")
	docKeys := map[string]bool{}
	byNorm := map[string]string{}
	norm := func(s string) string {
		var b strings.Builder
		for _, r := range strings.ToLower(s) {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	for _, d := range docs {
		docKeys[d.Key] = true
		if _, dup := byNorm[norm(d.Key)]; !dup {
			byNorm[norm(d.Key)] = d.Key
		}
	}
	uhjMsg := regexp.MustCompile(`^uhj_msg_(\d{8})_\d+$`)
	docKeyFor := func(workKey string) string {
		if alias, ok := docWorkAliases[workKey]; ok {
			return alias
		}
		if m := uhjMsg.FindStringSubmatch(workKey); m != nil && docKeys["uhj"+m[1]] {
			return "uhj" + m[1]
		}
		if canon, ok := byNorm[norm(workKey)]; ok {
			return canon
		}
		return workKey
	}

	blocksByDoc := map[string][]readingBlock{}
	for _, row := range doltQuery(`
		SELECT work_key, block_id, COALESCE(phelps,'')
		FROM passage_alignment`)[1:] {
		if len(row) < 3 {
			continue
		}
		k := docKeyFor(row[0])
		blocksByDoc[k] = append(blocksByDoc[k], readingBlock{BlockID: row[1], Code: row[2]})
	}

	// Held English text by exact code only. A bare-code join is usually
	// an excerpt of that work; concatenating its paragraph rows would
	// show the whole book per excerpt (wrong, and megabytes per page).
	// Bare entries without a whole-unit row keep code + phelps link.
	texts := map[string]string{}
	for _, row := range doltQuery(`
		SELECT phelps, text FROM writings
		WHERE language='en' AND phelps IS NOT NULL AND phelps <> ''
		  AND text IS NOT NULL AND text <> ''`)[1:] {
		if len(row) < 2 {
			continue
		}
		if _, dup := texts[row[0]]; !dup {
			texts[row[0]] = row[1]
		}
	}

	views := buildReadingViews(docs, blocksByDoc, texts)
	dir := filepath.Join(staticDir, "reading")
	must(os.MkdirAll(dir, 0755))
	striped, joinedText := 0, 0
	for _, d := range docs {
		v := views[d.Key]
		writeJSON(filepath.Join(dir, d.Key+".json"), v)
		for _, e := range v.Entries {
			if e.Striped {
				striped += e.Blocks
			} else if e.Text != "" {
				joinedText += e.Blocks
			}
		}
	}
	log.Printf("  %d reading views (%d striped blocks, %d joined blocks with held text)",
		len(views), striped, joinedText)
}

func writeJSON(path string, v any) {
	f, err := os.Create(path)
	must(err)
	defer f.Close()
	enc := json.NewEncoder(f)
	if err := enc.Encode(v); err != nil {
		log.Fatalf("json encode %s: %v", path, err)
	}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// queryFullText returns a map of phelps code → ordered text chunks (English)
// from the inventory_fulltext table, kept as separate parts for paginated display.
func queryFullText() map[string][]string {
	rows := doltQuery(`
		SELECT phelps, part, text
		FROM inventory_fulltext
		WHERE language = 'en'
		ORDER BY phelps, part
	`)
	type chunk struct {
		part int
		text string
	}
	chunks := map[string][]chunk{}
	for _, row := range rows[1:] {
		if len(row) < 3 {
			continue
		}
		var p int
		fmt.Sscanf(row[1], "%d", &p)
		chunks[row[0]] = append(chunks[row[0]], chunk{p, row[2]})
	}
	out := map[string][]string{}
	for pin, cs := range chunks {
		sort.Slice(cs, func(i, j int) bool { return cs[i].part < cs[j].part })
		parts := make([]string, len(cs))
		for i, c := range cs {
			parts[i] = c.text
		}
		out[pin] = parts
	}
	return out
}

// queryFullTextLanguages returns map of phelps → distinct languages present in
// inventory_fulltext (regardless of part count). Used to populate the inventory
// page's Translations column from fulltext availability rather than from the
// writings table (which only covers prayerbook prayers, not full tablets).
func queryFullTextLanguages(langNames map[string]string) map[string][]LangRef {
	rows := doltQuery(`
		SELECT DISTINCT phelps, language
		FROM inventory_fulltext
		WHERE phelps IS NOT NULL AND language IS NOT NULL
	`)
	out := map[string][]LangRef{}
	seen := map[string]map[string]bool{}
	for _, row := range rows[1:] {
		if len(row) < 2 {
			continue
		}
		ph, lang := row[0], row[1]
		if seen[ph] == nil {
			seen[ph] = map[string]bool{}
		}
		if seen[ph][lang] {
			continue
		}
		seen[ph][lang] = true
		out[ph] = append(out[ph], LangRef{Language: lang, LangName: langNames[lang]})
	}
	return out
}

// basePINKey strips a trailing 3-char alpha mnemonic suffix from a Phelps code.
// BH01313NAM → BH01313, AB04427GUI → AB04427, BH05849 → BH05849 (unchanged).
// loadOriginalLanguageSet reads the original_language key table into a
// base-PIN → language-set map. Returns nil if the table is empty/absent.
func loadOriginalLanguageSet() map[string]map[string]bool {
	rows := doltQuery(`SELECT phelps, languages FROM original_language`)
	if len(rows) < 2 {
		return nil
	}
	origSet := map[string]map[string]bool{} // base PIN → original language set
	for _, row := range rows[1:] {
		if len(row) < 2 {
			continue
		}
		set := map[string]bool{}
		for _, l := range strings.Split(row[1], ",") {
			if l = strings.TrimSpace(l); l != "" {
				set[l] = true
			}
		}
		origSet[row[0]] = set
	}
	return origSet
}

// Persian function words that essentially never occur in Arabic prose.
// Measured 2026-12-22 over the corpus: fa-labelled rows of fa-original
// works carry them at a median 16.6% of Arabic-script words (5th
// percentile 9.5%); fa-labelled rows of ar-original works mostly carry
// none, because the Persian edition of an Arabic original usually IS
// the Arabic text — Persian believers are expected to read the
// originals (Joop, 2026-12-22). The reverse does not hold: the Arabic
// world gets Arabic translations of Persian originals, so ar rows of
// fa-original works never join orig by this route.
var persianFunctionWords = map[string]bool{
	"است": true, "می": true, "را": true, "که": true, "در": true,
	"از": true, "این": true, "برای": true, "با": true, "شود": true,
	"نیست": true, "اگر": true, "چون": true, "هر": true, "خود": true,
	"چه": true, "نیز": true, "بود": true, "شده": true, "بر": true,
	"تا": true, "گردد": true, "شد": true, "دارد": true, "کرد": true,
	"نمی": true, "خواهد": true, "باشد": true, "کرده": true,
}

// persianMarkerCount counts Arabic-script words in text and how many of
// them are Persian function words. Orthography is normalised first
// (Arabic ي/ك/ة/ى and hamza forms fold to the Persian spellings, vowel
// marks and tatweel drop), because a Persian edition typesets Arabic
// text with Persian letterforms — script alone cannot tell the two
// apart, function words can.
func persianMarkerCount(text string) (markers, words int) {
	var word []rune
	flush := func() {
		if len(word) == 0 {
			return
		}
		words++
		if persianFunctionWords[string(word)] {
			markers++
		}
		word = word[:0]
	}
	for _, r := range text {
		switch {
		case r >= 0x064B && r <= 0x065F, r == 0x0670, r == 0x0640:
			// vowel marks / tatweel: part of the word, not part of its identity
		case r >= 0x0621 && r <= 0x064A, r >= 0x066E && r <= 0x06D3:
			switch r {
			case 'ي', 'ى', 'ئ':
				r = 'ی'
			case 'ك':
				r = 'ک'
			case 'ة':
				r = 'ه'
			case 'إ', 'أ', 'آ':
				r = 'ا'
			case 'ؤ':
				r = 'و'
			}
			word = append(word, r)
		default:
			flush()
		}
	}
	flush()
	return markers, words
}

// faArabicBases decides, per base PIN, whether the fa-labelled edition
// of an Arabic-original work carries the Arabic original rather than a
// Persian translation. The decision is per base, not per row: rubrics
// and notes around the Arabic text are legitimately Persian (PM182's
// fa blocks 7–14 complete the ar blocks 1–6, rubrics included), so a
// single row can look Persian while the edition is the original.
// Threshold: Persian function words at most 3% of Arabic-script words
// aggregated over the base's fa rows. On 2026-12-22 data that joins
// 157 of 172 ar-original bases with fa rows and excludes the 15 whose
// fa edition is a real Persian translation (density 3.7%–20%).
func faArabicBases(faTextsByBase map[string][]string) map[string]bool {
	out := map[string]bool{}
	for base, texts := range faTextsByBase {
		markers, words := 0, 0
		for _, t := range texts {
			m, w := persianMarkerCount(t)
			markers += m
			words += w
		}
		if words > 0 && float64(markers)/float64(words) <= 0.03 {
			out[base] = true
		}
	}
	return out
}

var faArabicOrigCache map[string]bool

// loadFaArabicOrigBases returns the ar-original bases whose fa-labelled
// rows carry the Arabic original (see faArabicBases), computed once
// from every fa row in writings so the prayers and writings pipelines
// make the same call for the same base. Orig is a thin layer on top:
// labels and provenance in Dolt stay untouched.
func loadFaArabicOrigBases(origSet map[string]map[string]bool) map[string]bool {
	if faArabicOrigCache != nil {
		return faArabicOrigCache
	}
	faArabicOrigCache = map[string]bool{}
	rows := doltQuery(`
		SELECT w.phelps, w.text
		FROM writings w
		JOIN original_language o ON o.phelps = LEFT(w.phelps, 7)
		WHERE w.language = 'fa' AND o.languages = 'ar'
		  AND w.phelps IS NOT NULL AND w.phelps <> ''
	`)
	byBase := map[string][]string{}
	for _, row := range rows[1:] {
		if len(row) < 2 {
			continue
		}
		base := phelpscode.BasePIN(row[0])
		if set := origSet[base]; set == nil || !set["ar"] || set["fa"] {
			continue
		}
		byBase[base] = append(byBase[base], row[1])
	}
	faArabicOrigCache = faArabicBases(byBase)
	log.Printf("  orig: fa-labelled Arabic original joins for %d of %d ar-original bases with fa rows (%d fa editions are Persian translations, left out)",
		len(faArabicOrigCache), len(byBase), len(byBase)-len(faArabicOrigCache))
	return faArabicOrigCache
}

// joinsOrig reports whether a row joins the synthetic 'orig' language:
// its language is one of the base PIN's original languages, or it is an
// fa-labelled row carrying the Arabic original of an ar-original work.
// Lookup is by true base PIN (phelpscode.BasePIN), never by display
// grouping key — the 9-char subnumbered grouping (Íqán, Memorials)
// silently missed original_language before 2026-12-22.
func joinsOrig(origSet map[string]map[string]bool, faArabic map[string]bool, phelps, lang string) bool {
	base := phelpscode.BasePIN(phelps)
	if set := origSet[base]; set != nil && set[lang] {
		return true
	}
	return lang == "fa" && faArabic[base]
}

// buildOrigCollection assembles the synthetic 'orig' language: every prayer
// row in its base PIN's original language (fa-labelled Arabic originals
// included, see joinsOrig). Rows keep their content and gain a Lang badge;
// versions stay unique so /p/?v= permalinks keep resolving to the real
// language (see versionIndex).
func buildOrigCollection(allPrayers map[string][]Prayer) []Prayer {
	origSet := loadOriginalLanguageSet()
	if origSet == nil {
		return nil
	}
	faArabic := loadFaArabicOrigBases(origSet)
	var out []Prayer
	seen := map[string]bool{} // version dedup across source languages
	for lang, prayers := range allPrayers {
		if lang == "orig" {
			continue
		}
		for _, p := range prayers {
			if !joinsOrig(origSet, faArabic, p.Phelps, lang) {
				continue
			}
			key := p.Version
			if key == "" {
				key = lang + "|" + p.Phelps
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			p.Lang = lang
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Phelps != out[j].Phelps {
			return out[i].Phelps < out[j].Phelps
		}
		return out[i].Version < out[j].Version
	})
	return out
}

// origLanguageName reads the display name for the synthetic 'orig' language
// from the i18n table (key language/orig), preferring en, then default.
func origLanguageName() string {
	rows := doltQuery(`SELECT language, value FROM i18n WHERE ` + "`key`" + ` = 'language/orig' AND language IN ('en','default')`)
	name := "Original"
	for _, row := range rows[1:] {
		if len(row) < 2 {
			continue
		}
		var v struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal([]byte(row[1]), &v); err == nil && v.Name != "" {
			name = v.Name
			if row[0] == "en" {
				break
			}
		}
	}
	return name
}

func basePINKey(pin string) string {
	n := len(pin)
	if n < 4 {
		return pin
	}
	suffix := pin[n-3:]
	for _, c := range suffix {
		if c < 'A' || c > 'Z' {
			return pin
		}
	}
	// Confirm char before suffix is a digit (part of the numeric ID, not a prefix letter)
	if pin[n-4] >= '0' && pin[n-4] <= '9' {
		return pin[:n-3]
	}
	return pin
}

// stripHTML removes HTML tags and collapses whitespace.
// firstLineSnippet renders an unnamed row as a short opening-words label for
// the related-prayers list. Rune-safe so ar/fa snippets don't split mid-character.
func firstLineSnippet(text string) string {
	s := stripHTML(text)
	r := []rune(s)
	if len(r) <= 60 {
		return s
	}
	cut := 60
	for i := 60; i > 30; i-- {
		if r[i] == ' ' {
			cut = i
			break
		}
	}
	return strings.TrimSpace(string(r[:cut])) + "…"
}

func stripHTML(s string) string {
	out := make([]byte, 0, len(s))
	inTag := false
	for i := 0; i < len(s); i++ {
		if s[i] == '<' {
			inTag = true
		} else if s[i] == '>' {
			inTag = false
			out = append(out, ' ')
		} else if !inTag {
			out = append(out, s[i])
		}
	}
	result := strings.Join(strings.Fields(string(out)), " ")
	return strings.TrimSpace(result)
}

// ── Data quality report ───────────────────────────────────────────────────
//
// Regenerated on every build, so it can never go stale relative to the data it
// describes. Each check is one query and states what it MEANS, not just a
// number: a count with no interpretation invites the wrong conclusion, and
// several of these numbers are healthy rather than alarming (a work held only
// in translation is normal; an unowned paragraph space is honest).

type qualityCheck struct {
	Name    string `json:"name"`
	Value   int    `json:"value"`
	Detail  string `json:"detail,omitempty"`
	Meaning string `json:"meaning"`
	Good    bool   `json:"good"` // true when the number is fine as it stands
}

type qualityGroup struct {
	Title  string         `json:"title"`
	Note   string         `json:"note,omitempty"`
	Checks []qualityCheck `json:"checks"`
}

type qualityReport struct {
	Generated string           `json:"generated"`
	Groups    []qualityGroup   `json:"groups"`
	Books     []qualityBook    `json:"books"`
	Langs     []qualityLangRow `json:"language_spread"`
}

type qualityBook struct {
	Key      string `json:"key"`
	Items    int    `json:"items"`
	WithText int    `json:"with_text"`
	Readable int    `json:"readable"`
	Excerpts int    `json:"excerpts"`
}

type qualityLangRow struct {
	Band  string `json:"band"`
	Works int    `json:"works"`
}

func qNum(q string) int {
	rows := doltQuery(q)
	if len(rows) < 2 || len(rows[1]) < 1 {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(rows[1][0]))
	return n
}

func writeQualityReport(dataDir string) {
	log.Println("→ data quality report...")

	coded := "phelps IS NOT NULL AND phelps <> ''"
	rep := qualityReport{Generated: time.Now().UTC().Format("2006-01-02")}

	rep.Groups = append(rep.Groups, qualityGroup{
		Title: "Scale",
		Note:  "What the catalogue holds.",
		Checks: []qualityCheck{
			{"Works named", qNum("SELECT COUNT(DISTINCT phelps) FROM writings WHERE " + coded), "", "Distinct codes. A code is a work: a tablet, a prayer within one, an excerpt that circulates on its own.", true},
			{"Texts held", qNum("SELECT COUNT(*) FROM writings"), "", "Rows — one work in one language, from one source.", true},
			{"Languages", qNum("SELECT COUNT(DISTINCT language) FROM writings WHERE language <> ''"), "", "Counting every language in which we hold at least one text.", true},
			{"Books catalogued", qNum("SELECT COUNT(DISTINCT collection_key) FROM writing_collections"), "", "Collections with a known item order.", true},
		},
	})

	noMajor := `SELECT COUNT(*) FROM (SELECT phelps FROM writings WHERE ` + coded +
		` AND phelps NOT LIKE 'TMP%' AND phelps NOT LIKE 'X%' GROUP BY phelps
		  HAVING SUM(language IN ('en','es','fr','de','pt','ru','zh-Hans','zh-Hant','ar','hi','id','nl'))=0) t`
	rep.Groups = append(rep.Groups, qualityGroup{
		Title: "Findability",
		Note:  "A work nobody can search for is, in practice, unnamed. This is the measure that matters most, and the one hardest to move.",
		Checks: []qualityCheck{
			{"Works in one language only", qNum("SELECT COUNT(*) FROM (SELECT phelps FROM writings WHERE " + coded + " GROUP BY phelps HAVING COUNT(DISTINCT language)=1) t"), "", "Usually an original with no translation yet. Not an error — no language is guaranteed to exist for any work — but it is the ceiling on who can read it.", false},
			{"Works in no widely-read language", qNum(noMajor), "", "Reachable only by someone who reads the original.", false},
			{"Works given an English first line", qNum(`SELECT COUNT(*) FROM (SELECT DISTINCT phelps FROM writings WHERE phelps REGEXP '^[A-Z]{2}[0-9]{5}$') b JOIN inventory i ON i.PIN=b.phelps WHERE i.` + "`First line (translated)`" + ` IS NOT NULL AND i.` + "`First line (translated)`" + ` <> '' AND NOT EXISTS (SELECT 1 FROM writings w WHERE w.phelps=b.phelps AND w.language='en')`), "", "Works holding no English text at all, for which the catalogue's own English opening is surfaced in search — so the work can be found and identified even where no translation exists. Counted over whole works only: attaching a tablet's opening to an excerpt of it would misstate what the excerpt is. Overlaps the row above without being a subset of it.", true},
		},
	})

	rep.Groups = append(rep.Groups, qualityGroup{
		Title: "Identity",
		Note:  "Every text must carry a name. A missing name is the one state the catalogue does not allow.",
		Checks: []qualityCheck{
			{"Texts with no code", qNum("SELECT COUNT(*) FROM writings WHERE phelps IS NULL OR phelps=''"), "", "Must be zero. A text with no name cannot gather its translations.", true},
			{"Identity pending (TMP)", qNum("SELECT COUNT(DISTINCT phelps) FROM writings WHERE phelps LIKE 'TMP%'"), "", "One work, identity not yet established. Constitutive but deferred — an honest state, not a defect.", true},
			{"Identity absent (X)", qNum("SELECT COUNT(DISTINCT phelps) FROM writings WHERE phelps LIKE 'X%'"), "", "Identity could not be established with the tools used. Reopened whenever better tools arrive.", true},
			{"Malformed codes", qNum(`SELECT COUNT(DISTINCT phelps) FROM writings WHERE ` + coded + ` AND phelps NOT REGEXP '^[A-Z]{1,2}[A-Z0-9]{4,}'`), "", "Codes that do not parse. Should be zero.", true},
		},
	})

	rep.Groups = append(rep.Groups, qualityGroup{
		Title: "Integrity",
		Note:  "Every reference should resolve. These are the checks that catch a rename that swept some tables but not all.",
		Checks: []qualityCheck{
			// NOT EXISTS, not LEFT JOIN ... IS NULL. Dolt's LeftOuterMergeJoin
			// with a residual sel: predicate misses matches and emits phantom
			// orphans (dolt#11350) — a real audit here once read 197 as ~15k
			// when a filter nudged the planner onto that path. Both queries
			// currently plan as LeftOuterLookupJoin and answer correctly, so
			// this is not a live bug; it removes the shape that lets one appear
			// silently, on a page whose whole job is to be trusted.
			{"Orphaned prayer-book entries", qNum("SELECT COUNT(*) FROM prayer_book_structure p WHERE NOT EXISTS (SELECT 1 FROM writings w WHERE w.phelps=p.phelps_code)"), "", "Structure rows pointing at a code that holds no text.", true},
			{"Orphaned relations", qNum("SELECT COUNT(*) FROM writing_related r WHERE NOT EXISTS (SELECT 1 FROM writings w WHERE w.phelps=r.phelps)"), "", "Link-outs pointing nowhere.", true},
			{"Texts that are empty", qNum("SELECT COUNT(*) FROM writings WHERE text IS NULL OR TRIM(text)=''"), "", "A row that names a work but holds no text for it, so it gathers nothing and gives a reader nothing.", false},
			{"Texts with leaked markup", qNum(`SELECT COUNT(*) FROM writings WHERE text LIKE '%<div%' OR text LIKE '%&lt;%'`), "", "Scraper residue, not markup as such. Stored HTML is normal here — 34,000 rows carry paragraph tags that render through Markdown — so this looks only for a stray <div wrapper or double-escaped markup, neither of which belongs in a text.", true},
		},
	})

	rep.Groups = append(rep.Groups, linguisticGroup())

	// "with_text" only asks whether the item's TABLET is held, which becomes
	// true for every item the moment a collection is anchored — a check that
	// cannot fail tells you nothing. "readable" asks the reader's question
	// instead: is there an English text at that code? For Prayers and
	// Meditations the two answers are 183 and 156, and the gap is the point.
	for _, r := range doltQuery(`
		SELECT wc.collection_key, COUNT(*) AS items,
		       SUM(EXISTS(SELECT 1 FROM writings w WHERE w.phelps = wc.phelps)) AS with_text,
		       SUM(EXISTS(SELECT 1 FROM writings w WHERE w.phelps = wc.phelps AND w.language='en')) AS readable,
		       SUM(wc.is_excerpt) AS excerpts
		FROM writing_collections wc GROUP BY wc.collection_key ORDER BY items DESC`)[1:] {
		if len(r) < 5 {
			continue
		}
		items, _ := strconv.Atoi(strings.TrimSpace(r[1]))
		with, _ := strconv.Atoi(strings.TrimSpace(r[2]))
		readable, _ := strconv.Atoi(strings.TrimSpace(r[3]))
		exc, _ := strconv.Atoi(strings.TrimSpace(r[4]))
		rep.Books = append(rep.Books, qualityBook{r[0], items, with, readable, exc})
	}

	for _, band := range []struct{ label, cond string }{
		{"1 language", "= 1"}, {"2", "= 2"}, {"3–5", "BETWEEN 3 AND 5"},
		{"6–20", "BETWEEN 6 AND 20"}, {"more than 20", "> 20"},
	} {
		rep.Langs = append(rep.Langs, qualityLangRow{band.label,
			qNum("SELECT COUNT(*) FROM (SELECT phelps FROM writings WHERE " + coded +
				" GROUP BY phelps HAVING COUNT(DISTINCT language) " + band.cond + ") t")})
	}

	// Checks that assert a zero must not keep claiming to be fine once they are
	// not. Their Good flag was hardcoded true, so a regression would have
	// rendered in the calm style and said nothing — the page would report the
	// fault and present it as health. Compute the flag from the value instead.
	mustBeZero := map[string]bool{
		"Texts with no code":                 true,
		"Malformed codes":                    true,
		"Orphaned prayer-book entries":       true,
		"Orphaned relations":                 true,
		"Texts with leaked markup":           true,
		"One item labelled as two languages": true,
	}
	for gi := range rep.Groups {
		for ci := range rep.Groups[gi].Checks {
			c := &rep.Groups[gi].Checks[ci]
			if mustBeZero[c.Name] {
				c.Good = c.Value == 0
			}
		}
	}

	writeJSON(filepath.Join(dataDir, "quality.json"), rep)
	log.Printf("  quality report: %d groups, %d books", len(rep.Groups), len(rep.Books))
}

// ── Linguistic proxies ────────────────────────────────────────────────────
//
// The structural checks above are exact. These are not: they are cheap signals
// that CORRELATE with the errors this corpus actually produces, and every one
// of them has a legitimate exception. None is a verdict; each is a place to
// look. They earn their keep by being computable over 60,000 rows in seconds,
// where reading them would take a lifetime and reading them across 500
// languages is not possible for any one person at all.
//
// Each proxy below is derived from a defect that really happened, not imagined.

// scriptOf classifies a rune into the writing system it belongs to. Only the
// systems present in this corpus are distinguished; everything else is "other"
// and never triggers a flag.
func scriptOf(r rune) string {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= 0x00C0 && r <= 0x024F:
		return "latin"
	case r >= 0x0600 && r <= 0x06FF, r >= 0x0750 && r <= 0x077F, r >= 0xFB50 && r <= 0xFDFF:
		return "arabic"
	case r >= 0x0400 && r <= 0x04FF:
		return "cyrillic"
	case r >= 0x0370 && r <= 0x03FF:
		return "greek"
	case r >= 0x0590 && r <= 0x05FF:
		return "hebrew"
	case r >= 0x0900 && r <= 0x097F:
		return "devanagari"
	case r >= 0x0E00 && r <= 0x0E7F:
		return "thai"
	case r >= 0x4E00 && r <= 0x9FFF, r >= 0x3040 && r <= 0x30FF:
		return "han"
	}
	return "other"
}

// expectedScript maps a language to the script its texts should be written in.
// Only languages whose script is unambiguous are listed — a language absent
// here is never flagged, which is the conservative direction.
var expectedScript = map[string]string{
	"ar": "arabic", "fa": "arabic", "ur": "arabic", "ps": "arabic", "sd": "arabic",
	"ru": "cyrillic", "uk": "cyrillic", "bg": "cyrillic", "mk": "cyrillic",
	"be": "cyrillic", "kk": "cyrillic", "ky": "cyrillic", "mn": "cyrillic",
	"el": "greek", "he": "hebrew", "hi": "devanagari", "ne": "devanagari",
	"mr": "devanagari", "sa": "devanagari", "th": "thai",
	"zh-Hans": "han", "zh-Hant": "han", "ja": "han",
	"en": "latin", "es": "latin", "fr": "latin", "de": "latin", "nl": "latin",
	"pt": "latin", "it": "latin", "pl": "latin", "sv": "latin", "da": "latin",
	"fi": "latin", "cs": "latin", "hu": "latin", "ro": "latin", "tr": "latin",
	"id": "latin", "vi": "latin", "af": "latin", "eo": "latin",
}

// dominantScript reports the script most of a text is written in, ignoring
// digits, spaces and punctuation, plus how dominant it is.
func dominantScript(s string) (string, float64) {
	counts := map[string]int{}
	total := 0
	for _, r := range s {
		if sc := scriptOf(r); sc != "other" {
			counts[sc]++
			total++
		}
	}
	if total < 20 { // too short to judge
		return "", 0
	}
	best, bestN := "", 0
	for sc, n := range counts {
		if n > bestN {
			best, bestN = sc, n
		}
	}
	return best, float64(bestN) / float64(total)
}

// normKey is a crude fingerprint for "is this the same text": letters and
// digits only, lowercased. Crude on purpose — it should survive differences in
// punctuation and markup, which vary by source for identical text.
func normKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// foldOrthography normalises Arabic/Persian letter variants and strips vowel
// marks, mirroring scripts/textnorm.py. Without it the SAME text written with
// ی vs ي, or ک vs ك, or with harakat, scores as unrelated: AB03082's two
// Persian rows scored 0.18 unfolded and 0.96 folded. ar/fa are the majority of
// what this check looks at, so the folding is not optional.
func foldOrthography(r rune) rune {
	switch r {
	case 'ي', 'ى', 'ﻰ', 'ﻱ':
		return 'ی'
	case 'ك':
		return 'ک'
	case 'أ', 'إ', 'آ', 'ٱ', 'ٲ', 'ٳ':
		return 'ا'
	case 'ة', 'ۀ':
		return 'ه'
	case 'ؤ':
		return 'و'
	case 'ئ':
		return 'ی'
	case 'ء', '‎', '‏':
		return -1
	case '‌', '​':
		// ZWNJ separates the parts of a Persian compound, and the same word is
		// written with it, with a space, or with neither. Mapping it to a space
		// makes all three tokenize alike — dropping it would not.
		return ' '
	}
	// harakat, tanwin, sukun, superscript alef, tatweel
	if (r >= 0x064B && r <= 0x0652) || r == 0x0670 || r == 0x0640 || (r >= 0x06D6 && r <= 0x06ED) {
		return -1
	}
	return r
}

// tokenSet splits a text into distinct lowercased word-ish tokens. Scripts
// without spaces would collapse to one token, so those are cut into characters
// instead — otherwise every Chinese text would look identical to every other.
func tokenSet(s string) map[string]bool {
	out := map[string]bool{}
	spaceless := 0
	for _, r := range s {
		if sc := scriptOf(r); sc == "han" || sc == "thai" {
			spaceless++
		}
	}
	if spaceless > 20 {
		for _, r := range s {
			if unicode.IsLetter(r) {
				out[string(r)] = true
			}
		}
		return out
	}
	s = strings.Map(foldOrthography, s)
	for _, f := range strings.Fields(strings.ToLower(s)) {
		t := strings.TrimFunc(f, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		if len([]rune(t)) > 1 {
			out[t] = true
		}
	}
	return out
}

// overlap is the share of the smaller set found in the larger — the same
// containment measure used elsewhere in this project, because one text being a
// shorter rendering of another is an extent relationship, not a conflict.
func overlap(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 1 // nothing to say
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	hit := 0
	for t := range a {
		if b[t] {
			hit++
		}
	}
	return float64(hit) / float64(len(a))
}

func linguisticGroup() qualityGroup {
	rows := doltQuery(`SELECT phelps, language, LEFT(text, 600) FROM writings
	                   WHERE phelps IS NOT NULL AND phelps <> '' AND text IS NOT NULL AND TRIM(text) <> ''`)

	var scriptMismatch int
	// Per code+language we keep a few token sets rather than just fingerprints:
	// two rows differing only in punctuation or source formatting are the same
	// text, and even two genuinely different TRANSLATIONS into one language share
	// most of their proper nouns. Only texts that barely overlap are suspicious.
	// Capped at 4 per group to bound memory.
	byCodeLang := map[string][]map[string]bool{}
	byText := map[string]map[string]bool{} // fingerprint → set of base codes

	for _, r := range rows[1:] {
		if len(r) < 3 {
			continue
		}
		code, lang, text := r[0], r[1], stripHTML(r[2])
		if strings.TrimSpace(text) == "" {
			continue
		}

		if want, known := expectedScript[lang]; known {
			if got, share := dominantScript(text); got != "" && got != want && share > 0.6 {
				scriptMismatch++
			}
		}

		fp := normKey(text)
		if len(fp) < 40 { // too short to fingerprint safely
			continue
		}
		// Short texts are excluded: at prayer length a rubric or a heading is a
		// large share of the words, so two identical prayers can score as
		// unrelated purely because one source prefixes "to be recited at noon".
		// The Short Obligatory Prayer is the worked example.
		ck := code + "|" + lang
		if len(strings.Fields(text)) >= 40 && len(byCodeLang[ck]) < 4 {
			byCodeLang[ck] = append(byCodeLang[ck], tokenSet(text))
		}

		base := phelpscode.Parse(code).Base
		if byText[fp] == nil {
			byText[fp] = map[string]bool{}
		}
		byText[fp][base] = true
	}

	divergent := 0
	for _, sets := range byCodeLang {
		if len(sets) < 2 {
			continue
		}
		// Flag only when some pair shares almost nothing. A second translation
		// into the same language still carries the same names and epithets;
		// a different prayer does not.
		worst := 1.0
		for i := 0; i < len(sets); i++ {
			for j := i + 1; j < len(sets); j++ {
				if o := overlap(sets[i], sets[j]); o < worst {
					worst = o
				}
			}
		}
		// 0.05, calibrated against the corpus: 566 groups fall under 0.3 and most
		// are simply second translations, while 111 fall under 0.05 and those
		// cluster in languages with plenty of data — where sharing nothing is
		// hard to explain innocently.
		if worst < 0.05 {
			divergent++
		}
	}
	shared := 0
	for _, bases := range byText {
		if len(bases) > 1 {
			shared++
		}
	}

	// One item, one source, one wording — but two language labels. The ar/fa
	// pair is EXCLUDED and must stay excluded: bahaiprayers.net serves the same
	// Arabic in both its Persian and its Arabic section, so the label there
	// records the section rather than the language. Run without that exception
	// this check reports 168 and 163 of the "fixes" would destroy correct rows.
	//
	// Deliberately its own query rather than computed from the loop above. That
	// loop reads LEFT(text,600) and fingerprints loosely, so two rows sharing an
	// opening, or differing only in punctuation, would register as one wording —
	// both of which make this LOOSER than the sweep the fix was verified against.
	// Exact text, full length, so the number on the page means what it says.
	// GROUP_CONCAT must stay OUT of the HAVING clause. With it there, and an
	// outer COUNT(*) around the derived table, Dolt fails with "unable to find
	// field with index 14 in row of 6 columns" — and doltQuery calls
	// log.Fatalf, so that would take the whole site build down. Selecting the
	// concatenation and filtering it outside returns the same answer and works.
	// Keyed on (phelps, text) alone. It used to require source_id <> '', which
	// silently excluded every bahai.org row — that source leaves source_id
	// empty — and so reported 0 while 75 groups existed, including 61 slots of
	// Words of Paradise where the Spanish, French and Portuguese rows hold the
	// English text verbatim. A must-be-zero check that cannot see a whole
	// source is worse than no check: it renders the fault as health.
	//
	// Variant labels of ONE language (gbm/gbm-b, gwi-b/gwi-c) are excluded —
	// those are two editions of the same language, not a mislabelling. ar/fa
	// stays excluded because there the label records which section of the
	// source a row came from.
	wrongLabel := qNum("SELECT COUNT(*) FROM (" +
		"SELECT phelps, MD5(text) AS h, " +
		"       GROUP_CONCAT(DISTINCT language ORDER BY language) AS langs, " +
		"       COUNT(DISTINCT SUBSTRING_INDEX(language,'-',1)) AS base_langs " +
		"FROM writings " +
		"WHERE phelps IS NOT NULL AND phelps <> '' AND LENGTH(text) > 200 " +
		"GROUP BY phelps, MD5(text) " +
		"HAVING COUNT(DISTINCT language) > 1) t " +
		"WHERE t.langs <> 'ar,fa' AND t.base_langs > 1")

	return qualityGroup{
		Title: "Linguistic signals",
		Note: "These are proxies, not proofs. Each correlates with a real class of error, " +
			"each has honest exceptions, and none should be acted on without reading the rows. " +
			"They exist because a corpus this size in this many languages cannot be checked by reading it.",
		Checks: []qualityCheck{
			{"Texts not in their language's script", scriptMismatch, "",
				"A row labelled Persian written in Latin letters, or the reverse. Usually a mislabelled language or a transliteration filed as the original. Only languages with an unambiguous script are tested, and only when one script dominates the text.", false},
			{"One code and language, two unrelated texts", divergent, "",
				"The same work claimed twice in one language by texts that share almost no words. Holding several renderings of a prayer in a language is normal and not counted here — a second translation still carries the same names and epithets. Texts under forty words are also left out, because at that length a rubric like <em>to be recited at noon</em> outweighs the prayer itself.", false},
			{"One item labelled as two languages", wrongLabel, "",
				"Byte-identical text carrying two different language labels, so one of them is wrong — invisible to a script test when the languages share an alphabet, as with Polish filed as Vietnamese or Slovak as Swedish. Most of the current count is a single fault: 61 paragraphs of the Words of Paradise whose Spanish, French and Portuguese rows hold the English text verbatim, so a reader asking for Spanish is served English. Persian/Arabic pairs are excluded by design — there the label records which section of the source a row came from — as are variant labels of one language, which are two editions rather than a mislabelling.", true},
			{"One text under two different works", shared, "",
				"Identical text filed under two codes. Sometimes a genuine duplicate from two sources, sometimes a work that has been split in two by mistake. Worth reading either way.", false},
		},
	}
}
