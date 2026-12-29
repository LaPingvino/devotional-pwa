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
  function presetList(presets, languages) {
    var out = presets.presets.map(function (p) {
      return { id: p.id, label: p.label, download: p.download || null,
               selection: clone(p.selection) };
    });
    var per = presets.perLanguage;
    languages.forEach(function (l) {
      var sel = JSON.parse(JSON.stringify(per.selectionTemplate)
        .replace(/\{code\}/g, l.code));
      out.push({
        id: per.idTemplate.replace('{code}', l.code),
        label: per.labelTemplate.replace('{name}', l.name) + ' (' + l.code + ')',
        download: {
          epub: per.downloadTemplate.epub.replace('{code}', l.code),
          pdf: per.downloadTemplate.pdf.replace('{code}', l.code)
        },
        selection: sel
      });
    });
    return out;
  }
  function clone(o) { return JSON.parse(JSON.stringify(o)); }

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
      } else if (p.source !== BOOK_SOURCE) return false;
      if (selection.categories &&
          selection.categories.indexOf(categoryOf(p).cat) < 0) return false;
      return true;
    });
    rows.sort(function (a, b) {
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

    var seenIDs = {}, firstID = {};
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
        if (g.name !== '') b.push(catLevel + ' ' + escapeDjot(g.name) + langAttr + '\n\n');
        g.prayers.forEach(function (p) {
          codes.push(sec.lang + ':' + p.phelps);
          var attr = '{.Meta #' + idOf(sec.lang, p.phelps);
          if (sec.lang !== opts.lang) attr += ' lang=' + sec.lang;
          attr += '}';
          b.push(attr + '\n' + escapeDjot(p.phelps) + '\n\n');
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
    return { dj: b.join(''), count: count, codes: codes };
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
      return { title: title, subtitle: langNames[c] || c, lang: c,
               stem: 'prayers_' + c };
    }
    var names = langCodes.map(function (c) { return langNames[c] || c; });
    return {
      title: title,
      subtitle: names.length <= 3 ? names.join(' + ')
        : langCodes.length + ' languages',
      lang: langCodes.indexOf('en') >= 0 ? 'en' : (langCodes[0] || 'en'),
      stem: selection.scriptFamily ? 'prayers_all_' + selection.scriptFamily
        : (selection.languages === 'all' ? 'prayers_all' : 'prayers_custom')
    };
  }

  return {
    BOOK_SOURCE: BOOK_SOURCE,
    presetList: presetList,
    resolveLanguages: resolveLanguages,
    bookPrayers: bookPrayers,
    categoryOf: categoryOf,
    assemble: assemble,
    bookMeta: bookMeta,
    escapeDjot: escapeDjot,
    prayerBlocks: prayerBlocks
  };
});
