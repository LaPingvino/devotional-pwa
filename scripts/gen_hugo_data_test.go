package main

import "testing"

// Run with: go test scripts/gen_hugo_data.go scripts/gen_hugo_data_test.go
// (scripts/ holds many package-main generators, so file-list mode it is.)

func TestPersianMarkerCount(t *testing.T) {
	// Arabic prose in Persian orthography: no Persian function words.
	m, w := persianMarkerCount("فی کلّ حین و علی کلّ شیء قدیر")
	if m != 0 || w != 8 {
		t.Errorf("arabic text: markers=%d words=%d, want 0/8", m, w)
	}
	// Persian prose: function words throughout.
	m, w = persianMarkerCount("این کتاب در عالم است و از برای هر نفسی که را")
	if m < 8 || w != 12 {
		t.Errorf("persian text: markers=%d words=%d, want >=8/12", m, w)
	}
	// Arabic orthography folds to Persian spellings before matching:
	// كه with Arabic kaf/yeh still counts as که.
	m, _ = persianMarkerCount("كه در")
	if m != 2 {
		t.Errorf("orthography fold: markers=%d, want 2", m)
	}
	// HTML and Latin rubric text contribute no Arabic-script words.
	m, w = persianMarkerCount("<p>PM 182</p>")
	if m != 0 || w != 0 {
		t.Errorf("html only: markers=%d words=%d, want 0/0", m, w)
	}
}

func TestFaArabicBases(t *testing.T) {
	arabic := "فی کل حین و علی کل شیء قدیر و انه لهو العلیم الحکیم"
	persian := "این کتاب در عالم است و از برای هر نفسی که در آن نظر کند"
	got := faArabicBases(map[string][]string{
		// fa edition is the Arabic original, Persian rubric included:
		// aggregate density stays under threshold (PM182 shape).
		"BH03447": {arabic, arabic, arabic, arabic, arabic, arabic, arabic, arabic, "اگر است در"},
		// fa edition is a real Persian translation: left out.
		"AB10769": {persian},
		// No Arabic-script words at all: no evidence, left out.
		"BH00001": {"<p></p>"},
	})
	if !got["BH03447"] {
		t.Error("BH03447 (fa-labelled Arabic + rubric) should join orig")
	}
	if got["AB10769"] {
		t.Error("AB10769 (Persian translation) should not join orig")
	}
	if got["BH00001"] {
		t.Error("empty text should not join orig")
	}
}

func TestJoinsOrig(t *testing.T) {
	origSet := map[string]map[string]bool{
		"BH03447": {"ar": true},
		"BH00002": {"fa": true},
		"BH00113": {"fa": true},
		"AB10769": {"ar": true},
	}
	faArabic := map[string]bool{"BH03447": true}
	cases := []struct {
		phelps, lang string
		want         bool
	}{
		{"BH03447:7", "fa", true},   // fa-labelled Arabic block joins
		{"BH03447:1", "ar", true},   // ar original joins
		{"BH03447:7", "en", false},  // translation never joins
		{"AB10769", "fa", false},    // Persian translation of ar original
		{"BH00113P71", "ar", false}, // ar translation of fa original: vice versa is not true
		{"BH00002:1:5", "fa", true}, // two-level colon code: base PIN lookup, not display grouping
		{"BH00002:1:5", "ar", false},
		{"XX00000", "ar", false}, // no original_language entry
	}
	for _, c := range cases {
		if got := joinsOrig(origSet, faArabic, c.phelps, c.lang); got != c.want {
			t.Errorf("joinsOrig(%s, %s) = %v, want %v", c.phelps, c.lang, got, c.want)
		}
	}
}

func TestBuildDocumentsMergesSources(t *testing.T) {
	colls := []docCollectionRow{
		{Key: "directivesfromtheguardian", Position: 2, Code: "SEBWAYL", Title: "28 Bahai WAY OF LIFE [SE mnemonic minted]"},
		{Key: "directivesfromtheguardian", Position: 1, Code: "SEALBSA", Title: "1 Stories"},
		{Key: "tababbas", Position: 1, Code: "", Title: "Tablet 1"},
		{Key: "aqdas", Position: 1, Code: "BH00001:1", Title: ""},
	}
	types := []WritingTypeDef{
		{Key: "aqdas", Title: "Kitáb-i-Aqdas", Author: "Bahá'u'lláh", AuthorPrefix: "BH", DBType: "aqdas"},
		{Key: "bayan_persian", Title: "Persian Bayán", Author: "The Báb", AuthorPrefix: "BB", DBType: "bayan_persian"},
	}
	works := []docAlignmentWork{
		{WorkKey: "directives_from_the_guardian", Blocks: 317, Joined: 317, Codes: []string{"SEALBSA", "SEBWAYL"}},
		{WorkKey: "kitab-i-aqdas", Blocks: 1145, Joined: 1145, Codes: []string{"BH00001:1", "UHAQDAS:no1"}},
		{WorkKey: "give_me_thy_grace", Blocks: 71, Joined: 0},
	}
	held := map[string][]string{"BH00001": {"ar", "en"}, "SEALBSA": {"en"}}
	typeLangs := map[string][]string{"bayan_persian": {"fa"}}
	docs := buildDocuments(colls, types, works, held, typeLangs)
	byKey := map[string]Document{}
	for _, d := range docs {
		byKey[d.Key] = d
	}
	if len(docs) != 5 {
		t.Fatalf("docs=%d want 5 (alias merge, no duplicates): %+v", len(docs), byKey)
	}
	dg := byKey["directivesfromtheguardian"]
	if dg.Group != "SE" || dg.Link != "/documents/directivesfromtheguardian/" || dg.Positions != 2 || dg.Coded != 2 || dg.Blocks != 317 {
		t.Errorf("directives merged wrong: %+v", dg)
	}
	if len(dg.Constituents) != 2 || dg.Constituents[0].Position != 1 || dg.Constituents[1].Title != "28 Bahai WAY OF LIFE" {
		t.Errorf("constituents not position-ordered/cleaned: %+v", dg.Constituents)
	}
	if dg.IdentityOnly {
		t.Error("directives has held en text via SEALBSA, not identity-only")
	}
	aq := byKey["aqdas"]
	if !aq.HasTypeDef || aq.Link != "/writings/aqdas/" || aq.Constituents != nil || aq.Blocks != 1145 {
		t.Errorf("aqdas type-def doc wrong: %+v", aq)
	}
	tab := byKey["tababbas"]
	if tab.Group != "AB" || tab.Author != "'Abdu'l-Bahá" {
		t.Errorf("tababbas override must group AB despite NULL constituents: %+v", tab)
	}
	if !tab.IdentityOnly || tab.Coded != 0 || len(tab.Constituents) != 1 || tab.Constituents[0].Code != "" {
		t.Errorf("NULL position must stay visible, identity-only: %+v", tab)
	}
	grace := byKey["give_me_thy_grace"]
	if !grace.TitleDerived || grace.Title != "Give Me Thy Grace" || grace.Group != "compilation" {
		t.Errorf("alignment-only doc derived title/group wrong: %+v", grace)
	}
	if byKey["bayan_persian"].IdentityOnly {
		t.Error("type-def doc with type langs must not be identity-only")
	}
	// Group order BB before BH before SE before compilation.
	if docs[0].Group != "BB" || docs[len(docs)-1].Group != "compilation" {
		t.Errorf("group ordering wrong: %s ... %s", docs[0].Group, docs[len(docs)-1].Group)
	}
}

// Regression (2026-12-25, live 480 docs): the same work under a squashed
// collection key and a separated alignment work_key showed twice —
// lights_of_guidance/Lightsofguidance, messages_to_canada/Messagescanada,
// unrestrained_as_the_wind/Unrestrainedasthewind, uhj_msg_*/uhj<date>.
func TestBuildDocumentsAliasDuplicates(t *testing.T) {
	colls := []docCollectionRow{
		{Key: "lightsofguidance", Position: 1, Code: "BH00001", Title: "x"},
		{Key: "messagescanada", Position: 1, Code: "SEAAAAA", Title: "x"},
		{Key: "unrestrainedasthewind", Position: 1, Code: "WNYCUAW", Title: "x"},
		{Key: "uhj20130724", Position: 1, Code: "UHASSSO", Title: "x"},
		{Key: "bahaiprayersselection", Position: 1, Code: "", Title: "x"},
	}
	works := []docAlignmentWork{
		{WorkKey: "lights_of_guidance", Blocks: 3463, Joined: 3040},
		{WorkKey: "messages_to_canada", Blocks: 3322, Joined: 3322},
		{WorkKey: "unrestrained_as_the_wind", Blocks: 877, Joined: 877},
		{WorkKey: "uhj_msg_20130724_001", Blocks: 15, Joined: 15},
		{WorkKey: "bahai_prayers_a_selection_of_prayers_revealed_by_bahaulla_b93e9c", Blocks: 983, Joined: 3},
	}
	docs := buildDocuments(colls, nil, works, nil, nil)
	if len(docs) != 5 {
		t.Fatalf("docs=%d want 5, alias duplicates not merged: %+v", len(docs), docs)
	}
	byKey := map[string]Document{}
	for _, d := range docs {
		byKey[d.Key] = d
		if d.TitleDerived {
			t.Errorf("%s title derived (%q), want sourced title", d.Key, d.Title)
		}
	}
	if d := byKey["lightsofguidance"]; d.Blocks != 3463 || d.Coded != 1 || d.Title != "Lights of Guidance" {
		t.Errorf("lights merged wrong: %+v", d)
	}
	if d := byKey["messagescanada"]; d.Blocks != 3322 || d.Coded != 1 {
		t.Errorf("canada merged wrong: %+v", d)
	}
	if d := byKey["uhj20130724"]; d.Blocks != 15 || d.Coded != 1 {
		t.Errorf("uhj letter merged wrong: %+v", d)
	}
	if d := byKey["bahaiprayersselection"]; d.Blocks != 983 {
		t.Errorf("prayers selection merged wrong: %+v", d)
	}
}

func TestInferDocGroupMajority(t *testing.T) {
	if g := inferDocGroup([]string{"SEAAAAA", "SEBBBBB", "BH00001", "XXEDTAA"}); g != "SE" {
		t.Errorf("majority SE: got %s", g)
	}
	if g := inferDocGroup([]string{"BH00001", "AB00001", "SEAAAAA", "UHAAAAA"}); g != "compilation" {
		t.Errorf("mixed compilation: got %s", g)
	}
	if g := inferDocGroup([]string{"WESBANE", "WITCINS"}); g != "W" {
		t.Errorf("W namespace: got %s", g)
	}
	if g := inferDocGroup(nil); g != "compilation" {
		t.Errorf("empty: got %s", g)
	}
}

func TestDocGroupOverrides(t *testing.T) {
	colls := []docCollectionRow{
		{Key: "worldsurvey", Position: 1, Code: "", Title: "TOC"},
		{Key: "consultationkolstoe", Position: 1, Code: "", Title: "Ch 1"},
		{Key: "jwta", Position: 1, Code: "", Title: "Section"},
		{Key: "mixedcoded", Position: 1, Code: "SEAAAAA", Title: "x"},
		{Key: "mixedcoded", Position: 2, Code: "SEBBBBB", Title: "y"},
	}
	docs := buildDocuments(colls, nil, nil, nil, nil)
	byKey := map[string]Document{}
	for _, d := range docs {
		byKey[d.Key] = d
	}
	if byKey["worldsurvey"].Group != "SE" || byKey["consultationkolstoe"].Group != "W" {
		t.Errorf("sourced overrides not applied: %+v", byKey)
	}
	if byKey["jwta"].Group != "compilation" {
		t.Errorf("mixed compilation must stay compilation: %+v", byKey["jwta"])
	}
	if byKey["mixedcoded"].Group != "SE" {
		t.Errorf("inference fallback broken: %+v", byKey["mixedcoded"])
	}
}

// Reading view (Joop, 2026-12-26): every document gets one; joined blocks
// show held text with code, striped blocks are labelled placeholders.
func TestBuildReadingEntries(t *testing.T) {
	blocks := []readingBlock{
		{BlockID: "w:sec:p:2", Code: "SEAAAAA"},
		{BlockID: "w:sec:p:1", Code: "SEAAAAA"},
		{BlockID: "w:sec:p:3", Code: ""},
		{BlockID: "w:sec:p:4", Code: ""},
		{BlockID: "w:sec:p:5", Code: "BH00001:5"},
		{BlockID: "w:sec:p:6", Code: "AB99999"},
	}
	texts := map[string]string{"SEAAAAA": "<p>held letter</p>", "BH00001:5": "<p>para five</p>"}
	entries := buildReadingEntries(blocks, texts)
	if len(entries) != 4 {
		t.Fatalf("entries=%d want 4 (grouped runs): %+v", len(entries), entries)
	}
	if entries[0].Code != "SEAAAAA" || entries[0].Blocks != 2 || entries[0].Text != "<p>held letter</p>" || entries[0].Striped {
		t.Errorf("joined run wrong: %+v", entries[0])
	}
	if !entries[1].Striped || entries[1].Blocks != 2 || entries[1].FirstBlock != "w:sec:p:3" || entries[1].LastBlock != "w:sec:p:4" {
		t.Errorf("striped placeholder run wrong: %+v", entries[1])
	}
	if entries[2].Text != "<p>para five</p>" {
		t.Errorf("colon paragraph text wrong: %+v", entries[2])
	}
	if entries[3].Striped || entries[3].Text != "" || entries[3].Code != "AB99999" {
		t.Errorf("joined-but-unheld must keep code, no invented text: %+v", entries[3])
	}
}

func TestReadingEntriesForEveryDocument(t *testing.T) {
	docs := []Document{
		{Key: "compilationofcompilations1", Title: "CoC1"},
		{Key: "identityonly", Title: "Identity", IdentityOnly: true,
			Constituents: []DocConstituent{{Position: 1, Code: "", Title: "Unidentified part"}}},
		{Key: "aqdas", Title: "Aqdas", HasTypeDef: true},
		{Key: "empty", Title: "Empty"},
	}
	blocksByDoc := map[string][]readingBlock{
		"compilationofcompilations1": {{BlockID: "c:s:p:1", Code: ""}},
		"aqdas":                       {{BlockID: "a:paragraphs:par:1", Code: "BH00001:1"}},
	}
	texts := map[string]string{"BH00001:1": "<p>aqdas one</p>"}
	views := buildReadingViews(docs, blocksByDoc, texts)
	if len(views) != len(docs) {
		t.Fatalf("views=%d want one per document %d", len(views), len(docs))
	}
	for _, d := range docs {
		v, ok := views[d.Key]
		if !ok || len(v.Entries) == 0 {
			t.Errorf("document %s has no reading view entries: %+v", d.Key, v)
		}
	}
	if !views["identityonly"].Entries[0].Striped {
		t.Errorf("identity-only uncoded constituent must be striped placeholder: %+v", views["identityonly"])
	}
	if views["aqdas"].Entries[0].Text != "<p>aqdas one</p>" {
		t.Errorf("aqdas joined text missing: %+v", views["aqdas"])
	}
}
