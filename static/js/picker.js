// Picker core: selection (presets as data) -> .dj book source.
// UMD: browser (window.picker) + Node (require) for headless verify.
//
// Data path: per-language prayer JSON from the site,
// /data/prayers/<code>.json (CORS-open, SW-cached in the PWA), plus
// /data/languages.json for the language list and a copy of
// prayer-book-presets.json for presets. The book a preset reproduces
// is gen_prayer_books.go's: source 'bahaiprayers.net' only, category
// and order from the en:bpnet prayer-book structure (JSON book_cats),
// grouped by category in first-appearance order after sorting by
// order_in_category then phelps code. Assembly mirrors that
// generator's dj()/prayerBlocks()/escapeDjot() so a preset pick and
// the prebuilt download carry the same prayers in the same order
// (modulo duplicate-code rows the JSON dedupes: en 443 unique codes
// vs 446 prebuilt entries).
(function (root, factory) {
  if (typeof module === 'object' && module.exports) module.exports = factory();
  else root.picker = factory();
})(typeof self !== 'undefined' ? self : this, function () {
  'use strict';
  var BOOK_SOURCE = 'bahaiprayers.net';
  var BOOK_STRUCTURE = 'en:bpnet';

  var BOOK_STYLES = [
    '[styles.paragraph.Normal]',
    'font = "Noto Serif"',
    'size = 11',
    'leading = 1.55',
    'space-after = "8pt"',
    '',
    '[styles.paragraph.Heading1]',
    'size = 17',
    'space-before = "0pt"',
    'color = "#1d4e6b"',
    '',
    '[styles.paragraph.Heading2]',
    'size = 14',
    'color = "#1d4e6b"',
    '',
    '[styles.paragraph.Meta]',
    'based-on = "Normal"',
    'size = 8',
    'color = "#767676"',
    'space-after = "2pt"',
    'keep-with-next = true',
    '',
    '[styles.paragraph.AlsoIn]',
    'based-on = "Normal"',
    'size = 8.5',
    'italic = true',
    'color = "#595959"',
    '',
    '[styles.paragraph.Verse]',
    'based-on = "Normal"',
    'italic = true',
    'indent-left = "0.35in"',
    '',
    '[styles.paragraph.Note]',
    'based-on = "Normal"',
    'size = 9.5',
    'italic = true',
    'color = "#444444"',
    '',
    '[styles.paragraph.BookTitle]',
    'based-on = "Normal"',
    'size = 30',
    'bold = true',
    'align = "center"',
    'color = "#1d4e6b"',
    'space-before = "140pt"',
    'space-after = "14pt"',
    '',
    '[styles.paragraph.BookSub]',
    'based-on = "Normal"',
    'size = 15',
    'align = "center"',
    'color = "#595959"',
    'space-after = "10pt"',
    '',
    '[styles.paragraph.Original]',
    'based-on = "Normal"',
    'space-after = "4pt"',
    '',
    '[styles.paragraph.Translit]',
    'based-on = "Normal"',
    'italic = true',
    'color = "#444444"',
    'space-after = "8pt"',
    '',
    '[styles.paragraph.OriginalLabel]',
    'based-on = "Normal"',
    'size = 8.5',
    'bold = true',
    'color = "#1d4e6b"',
    'space-after = "2pt"',
    'keep-with-next = true',
    '',
    '[styles.paragraph.BookCount]',
    'based-on = "Normal"',
    'size = 11',
    'align = "center"',
    'color = "#595959"',
    ''
  ].join('\n');

  // ── Presets / selection ──────────────────────────────────────────
  // selection: {languages: [codes]|"all", scriptFamily:
  // "latin"|"other"|null, phelpsOnly: code|null,
  // categories: [names]|null, formats: ["pdf","epub"]}
  // Presets are recipes, not one per language (Joop 2026-12-29):
  // a short list of meaningful books with parameters the reader
  // edits after loading (languages, grouping, original...).
  // Per-language books stay available as language-card selections
  // and as prebuilt downloads on /prayers/.
  function presetList(presets, languages) {
    return presets.presets.map(function (p) {
      return { id: p.id, label: p.label, template: p.template || null,
               params: p.params || [], download: p.download || null,
               selection: clone(p.selection) };
    });
  }
  function clone(o) { return JSON.parse(JSON.stringify(o)); }

  // Preset categories for the picker <select>: [{label, items:
  // [{preset, index}]}]. A category with no presets is dropped,
  // never rendered as an empty header (Joop 2026-12-29: the
  // "Per language" header outlived its presets).
  function presetGroups(presetOpts) {
    var defs = [
      { label: 'Current downloads', match: function (p) {
          return p.id.indexOf('lang:') !== 0; } },
      { label: 'Per language', match: function (p) {
          return p.id.indexOf('lang:') === 0; } }
    ];
    return defs.map(function (d) {
      return { label: d.label, items: presetOpts
        .map(function (p, i) { return { preset: p, index: i }; })
        .filter(function (x) { return d.match(x.preset); }) };
    }).filter(function (g) { return g.items.length > 0; });
  }

  // Fill-in-the-blank preset parameters (Joop 2026-12-29): $key
  // tokens in selection.languages are replaced by the chosen
  // value (e.g. $myLanguage -> "nl"), duplicates merged, order
  // kept. Returns a new selection; the preset stays untouched.
  function applyPresetParams(selection, values) {
    var sel = clone(selection);
    if (Array.isArray(sel.languages)) {
      var seen = {}, out = [];
      sel.languages.forEach(function (c) {
        var v = c.charAt(0) === '$' ? (values[c.slice(1)] || c) : c;
        if (!seen[v]) { seen[v] = true; out.push(v); }
      });
      sel.languages = out;
    }
    return sel;
  }

  // resolveLanguages: selection -> ordered language codes.
  // Order is languages.json order (the prebuilt combined/SOP order).
  // scriptFamily latin = all but the "other" list; other = that list;
  // English is in both (presets.scriptFamilies.alsoInBoth).
  function resolveLanguages(presets, languages, selection) {
    // 'orig' (Original) is a real section of the merged book
    // (284 bahaiprayers.net prayers; all = 11,685 unique codes)
    // but not of the phelps-only SOP book (prebuilt: 499
    // sections; with orig the picker assembled 500).
    var all = languages.map(function (l) { return l.code; })
      .filter(function (c) {
        return !/-translit$/.test(c) &&
               !(selection.phelpsOnly && c === 'orig');
      });
    var picked = selection.languages === 'all' ? all.slice()
      : all.filter(function (c) { return selection.languages.indexOf(c) >= 0; });
    if (selection.scriptFamily) {
      var other = {};
      presets.scriptFamilies.other.forEach(function (c) { other[c] = true; });
      var also = presets.scriptFamilies.alsoInBoth || [];
      picked = picked.filter(function (c) {
        if (also.indexOf(c) >= 0) return true;
        return selection.scriptFamily === 'other' ? !!other[c] : !other[c];
      });
    }
    return picked;
  }

  // ── Prayer rows ──────────────────────────────────────────────────
  function categoryOf(p) {
    var bc = p.book_cats && p.book_cats[BOOK_STRUCTURE];
    if (bc) return { cat: bc.cat || '', order: bc.order_in_cat || 9999 };
    return { cat: p.category || '', order: p.order_in_cat || 9999 };
  }
  // bookPrayers: one language's JSON -> the book's rows for it,
  // filtered and ordered as gen_prayer_books.go orders them.
  function bookPrayers(json, selection) {
    var rows = (json.prayers || []).filter(function (p) {
      if (!p.phelps) return false;
      // A phelps-only book (SOP preset) takes that prayer from any
      // source: BH11209 lives in 500 languages but only 106 of them
      // under bahaiprayers.net (bw17/sop_pdf/bw18 carry the rest),
      // and the prebuilt prayers_sop has all 500. Ordinary books
      // are bahaiprayers.net only, as gen_prayer_books.go queries.
      if (selection.phelpsOnly) {
        if (p.phelps !== selection.phelpsOnly) return false;
      } else if (selection.codeSet) {
        // Orthogonal collection: codes from any source (a code
        // collection may hold prayers outside the book source).
        if (selection.codeSet.indexOf(p.phelps) < 0) return false;
      } else if (p.source !== BOOK_SOURCE) return false;
      if (selection.categories &&
          selection.categories.indexOf(categoryOf(p).cat) < 0) return false;
      // Official English prayer book: only its prayer set (codes
      // supplied by the page from en.json), in its order.
      if (selection.officialCodes &&
          selection.officialCodes.indexOf(p.phelps) < 0) return false;
      return true;
    });
    rows.sort(function (a, b) {
      if (selection.codeOrder) {
        return selection.codeOrder.indexOf(a.phelps) -
               selection.codeOrder.indexOf(b.phelps);
      }
      if (selection.officialCodes) {
        return selection.officialCodes.indexOf(a.phelps) -
               selection.officialCodes.indexOf(b.phelps);
      }
      var d = categoryOf(a).order - categoryOf(b).order;
      return d !== 0 ? d : (a.phelps < b.phelps ? -1 : a.phelps > b.phelps ? 1 : 0);
    });
    return rows;
  }

  // ── .dj assembly (port of gen_prayer_books.go) ───────────────────
  function sanitizeText(s) {
    return String(s == null ? '' : s).replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f-\u009f\uf000-\uf8ff]/g, '');
  }
  function escapeDjot(s) {
    return String(s).replace(/[\\`*_[\]{}~^$|]/g, '\\$&');
  }
  function escapeLineStart(s) {
    if (!s) return s;
    if ('-+>'.indexOf(s[0]) >= 0) return '\\' + s;
    var m = s.match(/^(\d+)([.)])/);
    return m ? m[1] + '\\' + s.slice(m[1].length) : s;
  }
  function prayerBlocks(text) {
    var out = [], para = [];
    function flush() {
      if (para.length) { out.push(para.join('\n')); para = []; }
    }
    sanitizeText(text).split('\n').forEach(function (line) {
      var t = line.trim();
      if (t === '') flush();
      else if (t.indexOf('## ') === 0) { flush(); out.push('### ' + escapeDjot(t.slice(3))); }
      else if (t.indexOf('# ') === 0) { flush(); out.push('## ' + escapeDjot(t.slice(2))); }
      else if (t.indexOf('* ') === 0) { flush(); out.push('{.Verse}\n' + escapeDjot(t.slice(2))); }
      else if (t.indexOf('! ') === 0) { flush(); out.push('{.Note}\n' + escapeDjot(t.slice(2))); }
      else para.push(escapeLineStart(escapeDjot(t)));
    });
    flush();
    return out.join('\n\n');
  }


  // Logical language groups, derived from site data (script
  // families from presets, rtl flag + prayer_count from
  // languages.json). Selectable as units in the picker UI; counts
  // (languages, prayers) are computed by the page.
  function languageGroups(presets, languages) {
    var codes = languages.map(function (l) { return l.code; });
    var other = {};
    presets.scriptFamilies.other.forEach(function (c) { other[c] = true; });
    function pick(fn) { return languages.filter(fn).map(function (l) { return l.code; }); }
    return [
      { id: 'all', label: 'All languages', codes: codes },
      { id: 'latin', label: 'Latin & European scripts',
        codes: pick(function (l) { return !other[l.code] || l.code === 'en'; }) },
      { id: 'other', label: 'Asian & other scripts',
        codes: pick(function (l) { return !!other[l.code] || l.code === 'en'; }) },
      { id: 'rtl', label: 'Right-to-left',
        codes: pick(function (l) { return l.rtl; }) },
      { id: 'originals', label: 'Originals (Arabic, Persian, Original)',
        codes: pick(function (l) { return ['ar', 'fa', 'orig'].indexOf(l.code) >= 0; }) },
      { id: 'many100', label: '100+ prayers',
        codes: pick(function (l) { return (l.prayer_count || 0) >= 100; }) },
      { id: 'many20', label: '20+ prayers',
        codes: pick(function (l) { return (l.prayer_count || 0) >= 20; }) }
    ].filter(function (g) { return g.codes.length > 0; });
  }

  // origIndex: /data/prayers/orig.json -> {code: {text, lang}}.
  // The orig collection is already principled (original-language
  // rows only, fa-labelled Arabic originals included, lang badge
  // ar/fa). One row per code: bahaiprayers.net first (the book
  // source), then longest text.
  var ORIG_SOURCE_ORDER = ['bahaiprayers.net', 'reference.bahai.org',
    'bahai.org', 'bahaiprayers.app', 'inba-typed'];
  function origIndex(json) {
    var byCode = {};
    (json.prayers || []).forEach(function (p) {
      if (!p.phelps || !p.text) return;
      var cur = byCode[p.phelps];
      var rank = ORIG_SOURCE_ORDER.indexOf(p.source);
      if (rank < 0) rank = ORIG_SOURCE_ORDER.length;
      if (!cur || rank < cur.rank ||
          (rank === cur.rank && p.text.length > cur.text.length)) {
        byCode[p.phelps] = { text: p.text, lang: p.lang || 'ar', rank: rank };
      }
    });
    Object.keys(byCode).forEach(function (k) { delete byCode[k].rank; });
    return byCode;
  }

  // Companion original/transliteration text: strip book markers
  // (# headings, * verse, ! note) to plain paragraphs.
  function companionText(text) {
    return sanitizeText(text).split('\n').map(function (line) {
      return line.trim().replace(/^#{1,3} /, '').replace(/^[*!] /, '');
    }).join('\n');
  }

  // assemble: sections [{lang, name, prayers}] -> {dj, count, codes}
  // codes is the ordered "lang:CODE" list, for verification.
  function assemble(opts) {
    var sections = opts.sections.filter(function (s) { return s.prayers.length; });
    var count = sections.reduce(function (n, s) { return n + s.prayers.length; }, 0);
    var included = {};
    sections.forEach(function (s) { included[s.lang] = true; });
    // Also-in lists only languages where this book actually carries
    // the prayer (gen_prayer_books.go's translations map is
    // bahaiprayers.net-only; the JSON translations list is wider).
    var present = {};
    sections.forEach(function (s) {
      s.prayers.forEach(function (p) {
        (present[p.phelps] = present[p.phelps] || {})[s.lang] = true;
      });
    });
    var multi = sections.length > 1;
    var b = [];
    b.push('+++\n[meta]\n');
    b.push('title = ' + JSON.stringify(opts.title) + '\n' +
           'author = "Bahá\'í Writings"\n' +
           'lang = ' + JSON.stringify(opts.lang) + '\n' +
           'date = ' + JSON.stringify(opts.date) + '\n' +
           'paper = "a4"\n');
    b.push(BOOK_STYLES);
    b.push('+++\n\n');
    b.push('{.BookTitle}\n' + escapeDjot(opts.title) + '\n\n');
    if (opts.subtitle) b.push('{.BookSub}\n' + escapeDjot(opts.subtitle) + '\n\n');
    b.push('{.BookCount}\n' + count + ' prayers · holywritings.net\n\n');

    var seenIDs = {}, firstID = {}, origCount = 0;
    function idOf(lang, phelps) {
      var base = (lang + '-' + phelps).toLowerCase();
      seenIDs[base] = (seenIDs[base] || 0) + 1;
      return seenIDs[base] > 1 ? base + '-' + seenIDs[base] : base;
    }
    sections.forEach(function (sec) {
      sec.prayers.forEach(function (p) {
        var key = sec.lang + '\x00' + p.phelps;
        var id = idOf(sec.lang, p.phelps);
        if (!(key in firstID)) firstID[key] = id;
      });
    });
    seenIDs = {};
    var codes = [];
    if (opts.groupBy === 'prayer') {
      // Group by prayer, then language: one entry per prayer
      // (category chapter, prayer heading), original +
      // transliteration once, then each language's text labelled.
      var order = [], byCode = {};
      sections.forEach(function (sec) {
        sec.prayers.forEach(function (p) {
          if (!byCode[p.phelps]) {
            byCode[p.phelps] = { code: p.phelps, cat: categoryOf(p).cat,
                                 nativeCat: p.category || '', texts: [] };
            order.push(p.phelps);
          }
          byCode[p.phelps].texts.push({ sec: sec, p: p });
        });
      });
      var orderMap = opts.codeOrderMap || opts.officialOrder;
      if (orderMap) {
        order.sort(function (a, b2) {
          return (orderMap[a] == null ? 1e9 : orderMap[a]) -
                 (orderMap[b2] == null ? 1e9 : orderMap[b2]);
        });
      }
      var lastCat = null;
      order.forEach(function (code) {
        var e = byCode[code];
        if (e.cat !== lastCat) {
          lastCat = e.cat;
          var header = (opts.nativeHeaders && e.nativeCat) ? e.nativeCat : e.cat;
          if (header) b.push('# ' + escapeDjot(header) + '\n\n');
        }
        b.push('## ' + escapeDjot(code) + '\n\n');
        var orig = (opts.includeOrig && opts.origByCode)
          ? opts.origByCode[code] : null;
        var hasTranslation = e.texts.some(function (t) {
          return ['ar', 'fa', 'orig'].indexOf(t.sec.lang) < 0;
        });
        if (orig && hasTranslation) {
          origCount++;
          var olang = orig.lang === 'fa' ? 'fa' : 'ar';
          b.push('{.OriginalLabel}\nOriginal\n\n');
          b.push('{.Original lang=' + olang + '}\n' +
                 prayerBlocks(companionText(orig.text)) + '\n\n');
          if (opts.includeTranslit && opts.translitFn) {
            var ttext = opts.translitFn(companionText(orig.text), olang);
            if (ttext) {
              b.push('{.OriginalLabel}\nTransliteration\n\n');
              b.push('{.Translit}\n' + prayerBlocks(ttext) + '\n\n');
            }
          }
        }
        e.texts.forEach(function (t) {
          codes.push(t.sec.lang + ':' + code);
          b.push('{.OriginalLabel}\n' +
                 escapeDjot(t.sec.name || t.sec.lang) + '\n\n');
          var body = prayerBlocks(t.p.text);
          if (t.sec.lang !== opts.lang && body !== '') {
            body = '{lang=' + t.sec.lang + '}\n' + body;
          }
          b.push(body + '\n\n');
        });
      });
      return { dj: b.join(''), count: count, codes: codes,
               origCount: origCount };
    }
    sections.forEach(function (sec) {
      if (multi) b.push('# ' + escapeDjot(sec.name || sec.lang) + '\n\n');
      var catLevel = multi ? '##' : '#';
      var langAttr = sec.lang !== opts.lang ? ' {lang=' + sec.lang + '}' : '';
      var groups = [], catIdx = {};
      sec.prayers.forEach(function (p) {
        var cat = categoryOf(p).cat;
        if (!(cat in catIdx)) { catIdx[cat] = groups.length; groups.push({ name: cat, prayers: [] }); }
        groups[catIdx[cat]].prayers.push(p);
      });
      groups.forEach(function (g) {
        // Native section headers: the category name in this
        // section's own language (held per prayer), falling back
        // to the English structure name where none is held.
        var header = g.name;
        if (opts.nativeHeaders && g.prayers[0] && g.prayers[0].category) {
          header = g.prayers[0].category;
        }
        if (header !== '') b.push(catLevel + ' ' + escapeDjot(header) + langAttr + '\n\n');
        g.prayers.forEach(function (p) {
          codes.push(sec.lang + ':' + p.phelps);
          var attr = '{.Meta #' + idOf(sec.lang, p.phelps);
          if (sec.lang !== opts.lang) attr += ' lang=' + sec.lang;
          attr += '}';
          b.push(attr + '\n' + escapeDjot(p.phelps) + '\n\n');
          // Original together with the translation: original
          // first, then its transliteration, then the translation.
          // Quietly absent where no original is held (counted in
          // origCount so the page can say how many carry one).
          var orig = (opts.includeOrig && opts.origByCode &&
                      ['ar', 'fa', 'orig'].indexOf(sec.lang) < 0)
            ? opts.origByCode[p.phelps] : null;
          if (orig && companionText(orig.text) !== companionText(p.text)) {
            origCount++;
            var olang = orig.lang === 'fa' ? 'fa' : 'ar';
            // Plain "Original": fa-labelled rows may carry the
            // Arabic original, so a language name would mislead.
            b.push('{.OriginalLabel}\nOriginal\n\n');
            var obody = prayerBlocks(companionText(orig.text));
            b.push('{.Original lang=' + olang + '}\n' + obody + '\n\n');
            if (opts.includeTranslit && opts.translitFn) {
              var ttext = opts.translitFn(companionText(orig.text), olang);
              if (ttext) {
                b.push('{.OriginalLabel}\nTransliteration\n\n');
                b.push('{.Translit}\n' +
                       prayerBlocks(ttext) + '\n\n');
              }
            }
          }
          var body = prayerBlocks(p.text);
          if (sec.lang !== opts.lang && body !== '') body = '{lang=' + sec.lang + '}\n' + body;
          b.push(body + '\n\n');
          // No also-in in a phelps-only book: every section is the
          // same prayer, so the list would be the whole book
          // (prebuilt prayers_sop has none; with it, EPUB 451 KB
          // became 2.6 MB).
          // Multi-language: languages in this book carrying the
          // prayer, linked. Single-language: the JSON translations
          // list, plain text (prebuilt en book does this; its list
          // is bahaiprayers.net-only, the JSON's is a little wider).
          var also = opts.phelpsOnly ? [] : multi ?
            Object.keys(present[p.phelps] || {})
              .filter(function (l) { return l !== sec.lang; })
              .sort() :
            (p.translations || [])
              .map(function (t) { return t.language; })
              .filter(function (l, i, a) {
                return l !== sec.lang && l !== 'orig' &&
                       !/-translit$/.test(l) && a.indexOf(l) === i;
              })
              .sort();
          if (also.length) {
            var parts = also.map(function (l) {
              var target = firstID[l + '\x00' + p.phelps];
              return (multi && target) ? '[' + l + '](#' + target + ')' : l;
            });
            b.push('{.AlsoIn}\nAlso in: ' + parts.join(', ') + '\n\n');
          }
        });
      });
    });
    return { dj: b.join(''), count: count, codes: codes, origCount: origCount };
  }

  // ── Orthogonal collection sources (Joop 2026-12-29) ─────────────
  // A book is a collection built from composable sources, not one
  // mode: any prayer book, a collection of Phelps codes, a
  // favourite/named list, an active devotional program. Sources
  // union, dedupe by code; languages/orig/translit/grouping/format
  // apply on top unchanged. Presets are saved combinations.
  // source: {type:'book'|'codes'|'list'|'program', label,
  //          codes:[...]|null}  (null codes = unrestricted/full)
  function parseCodes(text) {
    var codes = [], invalid = [], seen = {};
    String(text || '').split(/[\s,;]+/).forEach(function (tok) {
      if (!tok) return;
      var base = tok.split(':')[0].toUpperCase();
      if (/^[A-Z]{2,4}[0-9]{4,6}[A-Z]{0,3}$/.test(base)) {
        if (!seen[base]) { seen[base] = true; codes.push(base); }
      } else invalid.push(tok);
    });
    return { codes: codes, invalid: invalid };
  }
  // resolveSources: union + dedupe. orderMode: 'source' (first
  // source wins position), 'official' (officialOrder map, then
  // source order), 'code' (alphabetical). unrestricted=true when a
  // full-book source makes the union everything.
  function resolveSources(sources, orderMode, officialOrder) {
    var unrestricted = sources.some(function (s) { return s.codes === null; });
    var seen = {}, codes = [];
    sources.forEach(function (s) {
      (s.codes || []).forEach(function (c) {
        if (!seen[c]) { seen[c] = true; codes.push(c); }
      });
    });
    if (orderMode === 'code') codes.sort();
    else if (orderMode === 'official' && officialOrder) {
      var pos = {};
      codes.forEach(function (c, i) { pos[c] = i; });
      codes.sort(function (a, b) {
        var oa = officialOrder[a] == null ? 1e9 : officialOrder[a];
        var ob = officialOrder[b] == null ? 1e9 : officialOrder[b];
        return oa !== ob ? oa - ob : pos[a] - pos[b];
      });
    }
    return { codes: codes, unrestricted: unrestricted };
  }

  // bookMeta: title/subtitle/lang/filename stem for a selection.
  function bookMeta(selection, langCodes, langNames) {
    var title = "Bahá'í Prayers";
    if (selection.phelpsOnly === 'BH11209' && langCodes.length > 1) {
      return { title: title, subtitle: 'Short Obligatory Prayer — all languages',
               lang: 'en', stem: 'prayers_sop' };
    }
    if (langCodes.length === 1) {
      var c = langCodes[0];
      var sfx = selection.includeTranslit ? ' + original & transliteration'
        : selection.includeOrig ? ' + original' : '';
      var ssfx = selection.includeTranslit ? '_orig_translit'
        : selection.includeOrig ? '_orig' : '';
      return { title: title, subtitle: (langNames[c] || c) + sfx, lang: c,
               stem: 'prayers_' + c + ssfx };
    }
    var suffix = selection.includeTranslit ? ' + original & transliteration'
      : selection.includeOrig ? ' + original' : '';
    var stemSuffix = selection.includeTranslit ? '_orig_translit'
      : selection.includeOrig ? '_orig' : '';
    if (langCodes.length === 1) { /* handled above */ }
    var names = langCodes.map(function (c) { return langNames[c] || c; });
    return {
      title: title,
      subtitle: (names.length <= 3 ? names.join(' + ')
        : langCodes.length + ' languages') + suffix,
      lang: langCodes.indexOf('en') >= 0 ? 'en' : (langCodes[0] || 'en'),
      stem: (selection.scriptFamily ? 'prayers_all_' + selection.scriptFamily
        : (selection.languages === 'all' ? 'prayers_all' : 'prayers_custom')) + stemSuffix
    };
  }

  return {
    BOOK_SOURCE: BOOK_SOURCE,
    presetList: presetList,
    presetGroups: presetGroups,
    applyPresetParams: applyPresetParams,
    resolveLanguages: resolveLanguages,
    bookPrayers: bookPrayers,
    categoryOf: categoryOf,
    assemble: assemble,
    languageGroups: languageGroups,
    origIndex: origIndex,
    companionText: companionText,
    bookMeta: bookMeta,
    parseCodes: parseCodes,
    resolveSources: resolveSources,
    escapeDjot: escapeDjot,
    prayerBlocks: prayerBlocks
  };
});
