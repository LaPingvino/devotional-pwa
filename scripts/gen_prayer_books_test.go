package main

import (
	"strings"
	"testing"

	"github.com/LaPingvino/inquire/bundle"
	"github.com/LaPingvino/inquire/model"
)

// A prayer's text must survive .dj generation and parsing unchanged:
// markup-looking text stays text.
func TestPrayerTextRoundTrip(t *testing.T) {
	texts := []string{
		"O God! Refresh and gladden my spirit.",
		"Text with *stars* and _underscores_ and [brackets](http://x) and {braces}.",
		"# A heading line\n\nBody after it, with a \\ backslash and `code`.",
		"* a verse line\n! a note line\n\nSecond paragraph\nwith a line break.",
		"ای پروردگار مهربان، این بنده را راه ده.",
		"Numbers 1. and - dashes at line starts\n- not a list\n1. not a list either",
	}
	for _, text := range texts {
		bk := book{
			base: "prayers_en", lang: "en", title: "Bahá'í Prayers", subtitle: "English",
			sections: []langSection{{lang: "en", lname: "English", prayers: []Prayer{
				{Language: "en", Phelps: "BH00001", Text: text, Category: "Humanity"},
			}}},
		}
		dj := bk.dj(nil, nil, "2026-12-29")
		b, err := bundle.Parse(dj)
		if err != nil {
			t.Fatalf("parse: %v\n%s", err, dj)
		}
		var plain []string
		model.Walk(b.Doc.Blocks, func(bl, _ *model.Block) bool {
			if s := strings.TrimSpace(model.PlainText(bl.Inlines)); s != "" {
				plain = append(plain, s)
			}
			return true
		})
		joined := strings.Join(plain, "\n")
		for _, want := range []string{"BH00001", "Humanity"} {
			if !strings.Contains(joined, want) {
				t.Errorf("lost %q in:\n%s", want, joined)
			}
		}
		// Every non-markup line of the prayer is present verbatim.
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(
				strings.TrimPrefix(line, "# "), "* "), "! "))
			if line != "" && !strings.Contains(joined, line) {
				t.Errorf("lost line %q in:\n%s\n.dj:\n%s", line, joined, dj)
			}
		}
	}
}

// The book's structure: title page, then one heading per category
// (grouped, not repeated per prayer), meta code before each prayer.
func TestBookStructure(t *testing.T) {
	bk := book{
		base: "prayers_en", lang: "en", title: "Bahá'í Prayers", subtitle: "English",
		sections: []langSection{{lang: "en", lname: "English", prayers: []Prayer{
			{Language: "en", Phelps: "BH00001", Text: "One.", Category: "A"},
			{Language: "en", Phelps: "BH00002", Text: "Two.", Category: "B"},
			{Language: "en", Phelps: "BH00003", Text: "Three.", Category: "A"},
		}}},
	}
	dj := bk.dj(map[string][]string{"BH00001": {"en", "fa"}}, nil, "2026-12-29")
	if n := strings.Count(dj, "\n# A\n"); n != 1 {
		t.Errorf("category A heading %d times:\n%s", n, dj)
	}
	if !strings.Contains(dj, "Also in: fa") {
		t.Errorf("also-in missing:\n%s", dj)
	}
	if _, err := bundle.Parse(dj); err != nil {
		t.Fatal(err)
	}
}
