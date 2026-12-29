// Prayer-book picker page: presets (saved selections) -> tweak ->
// generate PDF/EPUB on this device. Core selection/assembly logic
// is picker.js (window.picker); rendering is picker-worker.js
// (InQuire in WebAssembly). Prayer data is same-origin
// /data/prayers/<code>.json, already service-worker cached by the
// PWA. Nothing is uploaded.
//
// Parity note: generated books carry the same prayers as the
// prebuilt downloads for the same preset, modulo duplicate-code
// rows the per-language JSON dedupes (English preset: 443 unique
// prayers vs 446 prebuilt entries) and same-name variant order in
// the Short Obligatory Prayer book. The page says so plainly.
(function () {
  'use strict';
  var picker = /** @type {any} */ (window).picker;
  /** @returns {any} */
  function $(id) { return document.getElementById(id); }
  var logEl = $('picker-log');
  var logLines = [];
  function log(m) { logLines.push(m); logEl.textContent = logLines.join('\n'); }
  function setLog(m) { logLines = [m]; logEl.textContent = m; }

  var DATA = '/data/';
  var jsonCache = {};
  var presets = null, languages = [], presetOpts = [], langNames = {};
  var worker = null, generating = false;

  // Script faces served from /fonts/picker/ (Noto, SIL Open Font
  // License 1.1; copied there by cloudflare-build.sh). Latin, Greek
  // and Cyrillic print in Noto Serif itself. A script with no face
  // here (e.g. CJK — its face is too large to serve per-download)
  // stops PDF generation with a named error; EPUB needs no face.
  var SCRIPT_FONTS = {
    Arab: 'NotoNaskhArabic-Regular.ttf',
    Deva: 'NotoSerifDevanagari-Regular.ttf',
    Beng: 'NotoSerifBengali-Regular.ttf',
    Taml: 'NotoSerifTamil-Regular.ttf',
    Telu: 'NotoSerifTelugu-Regular.ttf',
    Mlym: 'NotoSerifMalayalam-Regular.ttf',
    Knda: 'NotoSerifKannada-Regular.ttf',
    Gujr: 'NotoSerifGujarati-Regular.ttf',
    Guru: 'NotoSerifGurmukhi-Regular.ttf',
    Hebr: 'NotoSerifHebrew-Regular.ttf',
    Ethi: 'NotoSerifEthiopic-Regular.ttf',
    Armn: 'NotoSerifArmenian-Regular.ttf',
    Thai: 'NotoSerifThai-Regular.ttf',
    Laoo: 'NotoSerifLao-Regular.ttf',
    Khmr: 'NotoSerifKhmer-Regular.ttf',
    Sinh: 'NotoSerifSinhala-Regular.ttf',
    Orya: 'NotoSerifOriya-Regular.ttf',
    Tibt: 'NotoSerifTibetan-Regular.ttf',
    Thaa: 'NotoSansThaana-Regular.ttf',
    Mymr: 'NotoSerifMyanmar-Regular.ttf'
  };
  // Unicode ranges -> ISO 15924 script, for face fetching and for
  // naming an uncovered script instead of printing tofu.
  var SCRIPT_RANGES = [
    [0x0590, 0x05FF, 'Hebr', 'Hebrew'], [0x0600, 0x06FF, 'Arab', 'Arabic'],
    [0x0750, 0x077F, 'Arab', 'Arabic'], [0x08A0, 0x08FF, 'Arab', 'Arabic'],
    [0xFB50, 0xFDFF, 'Arab', 'Arabic'], [0xFE70, 0xFEFF, 'Arab', 'Arabic'],
    [0x0780, 0x07BF, 'Thaa', 'Thaana'], [0x0900, 0x097F, 'Deva', 'Devanagari'],
    [0x0980, 0x09FF, 'Beng', 'Bengali'], [0x0A00, 0x0A7F, 'Guru', 'Gurmukhi'],
    [0x0A80, 0x0AFF, 'Gujr', 'Gujarati'], [0x0B00, 0x0B7F, 'Orya', 'Oriya'],
    [0x0B80, 0x0BFF, 'Taml', 'Tamil'], [0x0C00, 0x0C7F, 'Telu', 'Telugu'],
    [0x0C80, 0x0CFF, 'Knda', 'Kannada'], [0x0D00, 0x0D7F, 'Mlym', 'Malayalam'],
    [0x0D80, 0x0DFF, 'Sinh', 'Sinhala'], [0x0E00, 0x0E7F, 'Thai', 'Thai'],
    [0x0E80, 0x0EFF, 'Laoo', 'Lao'], [0x0F00, 0x0FFF, 'Tibt', 'Tibetan'],
    [0x1000, 0x109F, 'Mymr', 'Myanmar'], [0x10A0, 0x10FF, 'Geor', 'Georgian'],
    [0x1200, 0x137F, 'Ethi', 'Ethiopic'], [0x1780, 0x17FF, 'Khmr', 'Khmer'],
    [0x0530, 0x058F, 'Armn', 'Armenian'],
    [0x3040, 0x309F, 'Hira', 'Japanese hiragana'],
    [0x30A0, 0x30FF, 'Kana', 'Japanese katakana'],
    [0x4E00, 0x9FFF, 'Hans', 'CJK'],
    [0xAC00, 0xD7AF, 'Hang', 'Korean hangul']
  ];

  function scriptsIn(text) {
    var found = {};
    for (var i = 0; i < text.length; i++) {
      var c = text.charCodeAt(i);
      if (c < 0x0530) continue;
      for (var j = 0; j < SCRIPT_RANGES.length; j++) {
        var r = SCRIPT_RANGES[j];
        if (c >= r[0] && c <= r[1]) { found[r[2]] = r[3]; break; }
      }
    }
    return found;
  }

  async function getJSON(url) {
    if (jsonCache[url]) return jsonCache[url];
    var r = await fetch(url);
    if (!r.ok) throw new Error(url + ': HTTP ' + r.status);
    return jsonCache[url] = await r.json();
  }

  function currentSelection() {
    var checked = Array.from(document.querySelectorAll('#picker-langs input:checked'))
      .map(function (i) { return /** @type {any} */ (i).value; });
    var cats = $('picker-categories').value.split(',')
      .map(function (s) { return s.trim(); }).filter(Boolean);
    var family = /** @type {any} */ (document.querySelector('input[name=picker-family]:checked'));
    var format = /** @type {any} */ (document.querySelector('input[name=picker-format]:checked'));
    return {
      languages: checked.length === languages.length ? 'all' : checked,
      scriptFamily: (family && family.value) || null,
      phelpsOnly: $('picker-phelps').value.trim() || null,
      categories: cats.length ? cats : null,
      formats: [format ? format.value : 'epub']
    };
  }

  function applySelection(sel) {
    var codes = sel.languages === 'all'
      ? languages.map(function (l) { return l.code; }) : sel.languages;
    document.querySelectorAll('#picker-langs input').forEach(function (i) {
      var input = /** @type {any} */ (i);
      input.checked = codes.indexOf(input.value) >= 0;
    });
    document.querySelectorAll('input[name=picker-family]').forEach(function (r) {
      var radio = /** @type {any} */ (r);
      radio.checked = (radio.value || null) === (sel.scriptFamily || null) ||
                  (radio.value === '' && !sel.scriptFamily);
    });
    $('picker-phelps').value = sel.phelpsOnly || '';
    $('picker-categories').value = (sel.categories || []).join(', ');
    updateCount();
  }

  function estimatePrayers(sel, codes) {
    if (sel.phelpsOnly) return codes.length;
    var byCode = {};
    languages.forEach(function (l) { byCode[l.code] = l.prayer_count || 0; });
    return codes.reduce(function (n, c) { return n + (byCode[c] || 0); }, 0);
  }

  function updateCount() {
    if (!presets) return;
    var sel = currentSelection();
    var resolved = picker.resolveLanguages(presets, languages, sel);
    $('picker-lang-count').textContent =
      '(' + resolved.length + ' of ' + languages.length + ' languages, about ' +
      estimatePrayers(sel, resolved) + ' prayers)';
  }

  async function init() {
    presets = await getJSON(DATA + 'prayer-book-presets.json');
    languages = await getJSON(DATA + 'languages.json');
    languages.forEach(function (l) { langNames[l.code] = l.name; });
    presetOpts = picker.presetList(presets, languages);
    var sel = $('picker-preset');
    var g1 = document.createElement('optgroup'); g1.label = 'Current downloads';
    var g2 = document.createElement('optgroup'); g2.label = 'Per language';
    presetOpts.forEach(function (p, i) {
      var o = document.createElement('option');
      o.value = String(i); o.textContent = p.label;
      (p.id.indexOf('lang:') === 0 ? g2 : g1).appendChild(o);
    });
    sel.appendChild(g1); sel.appendChild(g2);
    $('picker-langs').innerHTML = languages.map(function (l) {
      return '<label data-name="' + (l.name + ' ' + l.code).toLowerCase() + '">' +
        '<input type="checkbox" value="' + l.code + '"> ' +
        l.name + ' (' + l.code + ', ' + l.prayer_count + ')</label>';
    }).join('');
    sel.onchange = function () {
      var p = presetOpts[Number(sel.value)];
      applySelection(p.selection);
      $('picker-preset-note').innerHTML = p.download
        ? 'Ready-made download: <a href="/downloads/' + p.download.epub + '">EPUB</a>' +
          ' · <a href="/downloads/' + p.download.pdf + '">PDF</a>' +
          ' — or tweak the selection below and make your own.'
        : 'No ready-made file for this selection; make it here.';
    };
    var enIdx = presetOpts.findIndex(function (p) { return p.id === 'lang:en'; });
    sel.value = String(enIdx >= 0 ? enIdx : 0);
    sel.onchange();
    document.querySelectorAll('#picker-langs input, input[name=picker-family]')
      .forEach(function (i) { /** @type {any} */ (i).onchange = updateCount; });
    $('picker-lang-filter').oninput = function (e) {
      var q = /** @type {any} */ (e.target).value.toLowerCase();
      document.querySelectorAll('#picker-langs label').forEach(function (l) {
        /** @type {any} */ (l).style.display = l.getAttribute('data-name').indexOf(q) >= 0 ? '' : 'none';
      });
    };
    $('picker-all-langs').onclick = function () {
      document.querySelectorAll('#picker-langs input')
        .forEach(function (i) { /** @type {any} */ (i).checked = true; });
      updateCount();
    };
    $('picker-no-langs').onclick = function () {
      document.querySelectorAll('#picker-langs input')
        .forEach(function (i) { /** @type {any} */ (i).checked = false; });
      updateCount();
    };
    $('picker-generate').disabled = false;
    setLog('Ready: ' + presetOpts.length + ' presets. ' +
           'Pick one, tweak it, generate your book.');
    // ?autotest=lang:en&format=epub — headless verification hook.
    var params = new URLSearchParams(location.search);
    var auto = params.get('autotest');
    if (auto) {
      var i = presetOpts.findIndex(function (p) { return p.id === auto; });
      if (i >= 0) { sel.value = String(i); sel.onchange(); }
      var fmt = params.get('format');
      if (fmt) {
        document.querySelectorAll('input[name=picker-format]').forEach(function (r) {
          var radio = /** @type {any} */ (r);
          radio.checked = radio.value === fmt;
        });
      }
      generate();
    }
  }

  async function fetchSections(sel, codes) {
    var sections = [], done = 0, queue = codes.slice();
    async function lane() {
      while (queue.length) {
        var code = queue.shift();
        var json = await getJSON(DATA + 'prayers/' + code + '.json');
        sections.push({ lang: code, name: langNames[code],
                        prayers: picker.bookPrayers(json, sel) });
        done++;
        if (done % 50 === 0 || done === codes.length) {
          log('Fetched prayer data: ' + done + '/' + codes.length + ' languages');
        }
      }
    }
    await Promise.all([lane(), lane(), lane(), lane(),
                       lane(), lane(), lane(), lane()]);
    sections.sort(function (a, b) {
      return codes.indexOf(a.lang) - codes.indexOf(b.lang);
    });
    return sections;
  }

  async function fetchFont(file, what) {
    var r = await fetch('/fonts/picker/' + file);
    if (!r.ok) throw new Error('font for ' + what + ' (' + file +
                               '): HTTP ' + r.status);
    return r.arrayBuffer();
  }

  // Faces for one PDF: Noto Serif family + one face per script the
  // book actually contains. Uncovered script = named error, no tofu.
  async function pdfFonts(dj) {
    var scripts = scriptsIn(dj);
    var uncovered = Object.keys(scripts)
      .filter(function (s) { return !SCRIPT_FONTS[s]; });
    if (uncovered.length) {
      throw new Error('PDF cannot print ' +
        uncovered.map(function (s) { return scripts[s] + ' (' + s + ')'; }).join(', ') +
        ' yet — no face is served for that script. ' +
        'The EPUB of the same selection works, and the ready-made ' +
        'downloads cover it.');
    }
    var family = [
      { family: 'Noto Serif', style: '', file: 'NotoSerif-Regular.ttf' },
      { family: 'Noto Serif', style: 'bold', file: 'NotoSerif-Bold.ttf' },
      { family: 'Noto Serif', style: 'italic', file: 'NotoSerif-Italic.ttf' },
      { family: 'Noto Serif', style: 'bolditalic', file: 'NotoSerif-BoldItalic.ttf' }
    ];
    var familyFonts = [];
    for (var i = 0; i < family.length; i++) {
      try {
        familyFonts.push({ family: family[i].family, style: family[i].style,
                           buf: await fetchFont(family[i].file, 'Latin text') });
      } catch (e) {
        if (!family[i].style) throw e; // regular is required; styles fall back
      }
    }
    var scriptFonts = [];
    var codes = Object.keys(scripts);
    for (var j = 0; j < codes.length; j++) {
      scriptFonts.push({ script: codes[j],
        buf: await fetchFont(SCRIPT_FONTS[codes[j]], scripts[codes[j]]) });
    }
    return { familyFonts: familyFonts, scriptFonts: scriptFonts };
  }

  async function generate() {
    if (generating) return;
    generating = true;
    var btn = $('picker-generate'), cancel = $('picker-cancel');
    btn.disabled = true; cancel.hidden = false;
    var t0 = performance.now();
    try {
      var sel = currentSelection();
      var codes = picker.resolveLanguages(presets, languages, sel);
      if (!codes.length) throw new Error('No languages selected.');
      var format = sel.formats[0];
      var estimate = estimatePrayers(sel, codes);
      // Size guard, from measured render times (English, 446
      // prayers: ~7 s EPUB here; all-languages did not finish in
      // 280 s). Big selections belong to the ready-made downloads.
      if (estimate > 2500) {
        setLog('That selection is about ' + estimate + ' prayers — ' +
          'too large to render in a browser tab. Use the ready-made ' +
          'all-languages download instead (EPUB, or the PDF joined ' +
          'from parts), or narrow the selection.');
        $('picker-preset-note').innerHTML =
          'Ready-made: <a href="/downloads/prayers_all.epub">All languages — EPUB</a>' +
          ' · <a href="/prayers/">All languages — PDF (joined from parts)</a>';
        return;
      }
      setLog('Selection: ' + codes.length + ' languages, about ' +
             estimate + ' prayers, ' + format.toUpperCase() +
             (estimate > 1000 ? ' — this can take a minute or two.' : ''));
      var sections = await fetchSections(sel, codes);
      var meta = picker.bookMeta(sel, codes, langNames);
      var book = picker.assemble({
        sections: sections, title: meta.title, subtitle: meta.subtitle,
        lang: meta.lang, date: new Date().toISOString().slice(0, 10),
        phelpsOnly: sel.phelpsOnly
      });
      if (!book.count) throw new Error('Selection matches no prayers.');
      log('Assembled ' + book.count + ' prayers.');
      var fonts = { familyFonts: [], scriptFonts: [] };
      if (format === 'pdf') {
        log('Fetching fonts for the scripts in this book…');
        fonts = await pdfFonts(book.dj);
      } else {
        // EPUB cover title is typeset with the text face.
        fonts.familyFonts.push({ family: 'Noto Serif', style: '',
          buf: await fetchFont('NotoSerif-Regular.ttf', 'cover title') });
        var scripts = scriptsIn(meta.title + ' ' + (meta.subtitle || ''));
        var codes2 = Object.keys(scripts).filter(function (s) {
          return SCRIPT_FONTS[s];
        });
        for (var k = 0; k < codes2.length; k++) {
          fonts.scriptFonts.push({ script: codes2[k],
            buf: await fetchFont(SCRIPT_FONTS[codes2[k]], scripts[codes2[k]]) });
        }
      }
      // Fresh worker per book; terminated after (wasm memory never
      // shrinks, so recycling is how it is released). Cancel = the
      // same terminate, mid-render.
      worker = new Worker('/js/picker-worker.js');
      var transfer = fonts.familyFonts.map(function (f) { return f.buf; })
        .concat(fonts.scriptFonts.map(function (f) { return f.buf; }));
      var result = await new Promise(function (resolve, reject) {
        var timer = setInterval(function () {
          logEl.textContent = logLines.join('\n') + '\n… ' +
            Math.round((performance.now() - t0) / 1000) + 's elapsed';
        }, 1000);
        worker.onmessage = function (e) {
          if (e.data.stage) { log(e.data.stage); return; }
          clearInterval(timer);
          if (e.data.error) reject(new Error(e.data.error));
          else resolve(e.data);
        };
        worker.onerror = function (e) {
          clearInterval(timer);
          reject(new Error(e.message || 'render worker failed'));
        };
        cancel.onclick = function () {
          clearInterval(timer);
          if (worker) { worker.terminate(); worker = null; }
          reject(new Error('Cancelled.'));
        };
        worker.postMessage({
          dj: book.dj, format: format, title: meta.title,
          subtitle: meta.subtitle, lang: meta.lang,
          identifier: 'urn:holywritings:picker:' + meta.stem,
          familyFonts: fonts.familyFonts, scriptFonts: fonts.scriptFonts
        }, transfer);
      });
      var blob = new Blob([result.bytes],
        { type: format === 'pdf' ? 'application/pdf' : 'application/epub+zip' });
      var a = document.createElement('a');
      a.href = URL.createObjectURL(blob);
      a.download = meta.stem + '.' + format;
      document.body.appendChild(a);
      a.click();
      a.remove();
      /** @type {any} */ (window).__pickerDone = { name: a.download, size: result.bytes.byteLength,
                              pages: result.pages || 0,
                              ms: Math.round(performance.now() - t0),
                              count: book.count };
      log('Done: ' + a.download + ', ' +
          Math.round(result.bytes.byteLength / 1024) + ' KB' +
          (result.pages ? ', ' + result.pages + ' pages' : '') + ', ' +
          Math.round((performance.now() - t0) / 100) / 10 + 's total.');
    } catch (e) {
      log('Could not generate: ' + e.message);
      /** @type {any} */ (window).__pickerError = e.message;
    } finally {
      if (worker) { worker.terminate(); worker = null; }
      generating = false;
      btn.disabled = false; cancel.hidden = true;
    }
  }

  $('picker-generate').onclick = generate;
  init().catch(function (e) { setLog('Could not load: ' + e.message); });
})();
