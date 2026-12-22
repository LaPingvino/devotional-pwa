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
