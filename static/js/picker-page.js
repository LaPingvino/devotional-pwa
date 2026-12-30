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

  var groups = [];
  // Active preset + its filled blanks (Joop 2026-12-29): the whole
  // picker reflects the preset; any diverging manual change marks
  // it modified instead of silently still claiming the preset.
  var activePreset = null, presetValues = {}, presetSnapshot = null;
  function snapshotOf(sel) {
    var langs = sel.languages === 'all' ? 'all'
      : sel.languages.slice().sort();
    return JSON.stringify({
      languages: langs, scriptFamily: sel.scriptFamily || null,
      phelpsOnly: sel.phelpsOnly || null,
      sources: (sel.sources || []).map(function (x) {
        return [x.type, x.book || '', x.label,
                x.codes === null ? null
                  : Array.isArray(x.codes) ? x.codes.slice().sort()
                  : x.codes];
      }),
      orderMode: sel.orderMode || 'source',
      categories: sel.categories ? sel.categories.slice().sort() : null,
      includeOrig: !!sel.includeOrig,
      includeTranslit: !!sel.includeTranslit,
      groupBy: sel.groupBy || 'language',
      nativeHeaders: !!sel.nativeHeaders,
      officialOnly: !!sel.officialOnly,
      formats: sel.formats || ['epub']
    });
  }
  function presetTitle() {
    if (!activePreset) return '';
    var t = activePreset.template || activePreset.label;
    (activePreset.params || []).forEach(function (param) {
      var v = presetValues[param.key];
      t = t.split('{' + param.key + '}').join(langNames[v] || v || param.label);
    });
    return t;
  }
  function refreshActiveNote(sel) {
    var el = $('picker-active-preset');
    if (!el || !activePreset) return;
    var modified = presetSnapshot !== null &&
      snapshotOf(sel || currentSelection()) !== presetSnapshot;
    el.textContent = (modified ? 'Modified from preset: ' : 'Active preset: ') +
      presetTitle() +
      (modified ? ' — custom selection' : '');
    el.style.color = modified ? 'var(--accent-dark)' : 'var(--ink)';
  }
  // Orthogonal collection sources (Joop 2026-12-29): union of
  // book / codes / saved list / program sources; see picker.js.
  var sources = [];
  function renderSources() {
    var el = $('picker-sources');
    if (!sources.length) {
      el.innerHTML = '<span style="color:var(--text-secondary); font-size:.92rem;">' +
        'No sources — every prayer in the chosen languages.</span>';
      return;
    }
    el.innerHTML = sources.map(function (src, i) {
      return '<div class="source"><strong>' + src.label + '</strong>' +
        '<span class="count">' + src.type + ' · ' +
        (src.codes === null ? 'all prayers'
          : src.codes === 'official' ? 'official selection'
          : Array.isArray(src.codes) ? src.codes.length + ' codes'
          : src.codes) +
        '</span>' +
        '<button type="button" data-src-up="' + i + '">↑</button>' +
        '<button type="button" data-src-down="' + i + '">↓</button>' +
        '<button type="button" data-src-remove="' + i + '">remove</button></div>';
    }).join('');
    el.querySelectorAll('button').forEach(function (b) {
      var btn = /** @type {any} */ (b);
      btn.onclick = function () {
        var up = btn.dataset.srcUp, down = btn.dataset.srcDown,
            rem = btn.dataset.srcRemove;
        if (rem !== undefined) sources.splice(Number(rem), 1);
        else if (up !== undefined && Number(up) > 0) {
          var i = Number(up), t = sources[i - 1];
          sources[i - 1] = sources[i]; sources[i] = t;
        } else if (down !== undefined && Number(down) < sources.length - 1) {
          var j = Number(down), t2 = sources[j + 1];
          sources[j + 1] = sources[j]; sources[j] = t2;
        }
        renderSources(); updateCount();
      };
    });
  }
  function addSource(src) { sources.push(src); renderSources(); updateCount(); }
  function savedLists() {
    var hw = /** @type {any} */ (window).hwCollections;
    return hw && hw.list ? hw.list() : [];
  }
  function refreshListSelect() {
    var sel = $('picker-add-list');
    sel.innerHTML = savedLists().map(function (c) {
      var name = c.id === 'favorites' ? 'Favorites'
        : c.id === 'readlater' ? 'Read later' : (c.name || c.id);
      return '<option value="' + c.id + '">' + name +
        ' (' + (c.items || []).length + ')</option>';
    }).join('');
  }
  function sameSet(a, b) {
    if (a.length !== b.length) return false;
    var set = {};
    a.forEach(function (c) { set[c] = true; });
    return b.every(function (c) { return set[c]; });
  }
  function currentSelection() {
    var checked = Array.from(document.querySelectorAll('#picker-langs input:checked'))
      .map(function (i) { return /** @type {any} */ (i).value; });
    var cats = Array.from(document.querySelectorAll('#picker-categories input:checked'))
      .map(function (i) { return /** @type {any} */ (i).value; });
    var format = /** @type {any} */ (document.querySelector('input[name=picker-format]:checked'));
    // Script family is derived: a selection equal to the Latin or
    // other group keeps that family's book name (preset parity).
    var family = null;
    groups.forEach(function (g) {
      if ((g.id === 'latin' || g.id === 'other') && sameSet(checked, g.codes)) {
        family = g.id;
      }
    });
    return {
      languages: checked.length === languages.length ? 'all' : checked,
      scriptFamily: family,
      phelpsOnly: (sources.length === 1 && sources[0].book === 'sop')
        ? 'BH11209' : null,
      sources: sources.slice(),
      orderMode: (/** @type {any} */ (document.querySelector(
        'input[name="picker-order"]:checked')) || {}).value || 'source',
      categories: cats.length ? cats : null,
      includeOrig: $('picker-orig').checked || $('picker-translit').checked,
      includeTranslit: $('picker-translit').checked,
      underlineDigraphs: $('picker-underline-digraphs').checked,
      groupBy: (/** @type {any} */ (document.querySelector(
        'input[name="picker-groupby"]:checked')) || {}).value || 'language',
      nativeHeaders: $('picker-native').checked,
      officialOnly: $('picker-official').checked,
      formats: [format ? format.value : 'epub']
    };
  }

  function applySelection(sel) {
    var codes = sel.languages === 'all'
      ? languages.map(function (l) { return l.code; }) : sel.languages;
    if (sel.scriptFamily && presets) {
      codes = picker.resolveLanguages(presets, languages, sel);
    }
    document.querySelectorAll('#picker-langs input').forEach(function (i) {
      var input = /** @type {any} */ (i);
      input.checked = codes.indexOf(input.value) >= 0;
      var card = input.closest('.lang-card');
      if (card) card.classList.toggle('selected', input.checked);
    });
    sources = (sel.sources || []).map(function (x) {
      return { type: x.type, book: x.book || null, label: x.label,
               codes: x.codes === null ? null : (x.codes || []).slice() };
    });
    if (!sources.length && sel.phelpsOnly) {
      sources = [{ type: 'book', book: 'sop',
                   label: 'Short Obligatory Prayer', codes: ['BH11209'] }];
    }
    if (!sources.length && sel.officialOnly) {
      sources = [{ type: 'book', book: 'official',
                   label: 'Official English prayer book', codes: 'official' }];
    }
    document.querySelectorAll('input[name="picker-order"]').forEach(function (i) {
      /** @type {any} */ (i).checked =
        /** @type {any} */ (i).value === (sel.orderMode || 'source');
    });
    renderSources();
    document.querySelectorAll('#picker-categories input').forEach(function (i) {
      var input = /** @type {any} */ (i);
      input.checked = !!sel.categories &&
        sel.categories.indexOf(input.value) >= 0;
    });
    $('picker-translit').checked = !!sel.includeTranslit;
    $('picker-underline-digraphs').checked = !!sel.underlineDigraphs;
    $('picker-orig').checked = !!sel.includeOrig || !!sel.includeTranslit;
    document.querySelectorAll('input[name="picker-groupby"]')
      .forEach(function (i) {
        /** @type {any} */ (i).checked =
          /** @type {any} */ (i).value === (sel.groupBy || 'language');
      });
    $('picker-native').checked = !!sel.nativeHeaders;
    $('picker-official').checked = !!sel.officialOnly;
    updateCount();
  }

  function estimatePrayers(sel, codes) {
    if (sel.sources && sel.sources.length &&
        !sel.sources.some(function (x) { return x.codes === null; })) {
      var seen = {}, n = 0;
      sel.sources.forEach(function (x) {
        (x.codes === 'official' ? Array.from({ length: 443 }) : x.codes || [])
          .forEach(function (c, i) {
            var k = x.codes === 'official' ? 'official' + i : c;
            if (!seen[k]) { seen[k] = true; n++; }
          });
      });
      return n * Math.max(codes.length, 1);
    }
    if (sel.phelpsOnly) return codes.length;
    var byCode = {};
    languages.forEach(function (l) { byCode[l.code] = l.prayer_count || 0; });
    return codes.reduce(function (n, c) { return n + (byCode[c] || 0); }, 0);
  }

  function updateCount() {
    if (!presets) return;
    var sel = currentSelection();
    refreshActiveNote(sel);
    var resolved = picker.resolveLanguages(presets, languages, sel);
    var shown = 0;
    document.querySelectorAll('#picker-langs .lang-card').forEach(function (c) {
      if (/** @type {any} */ (c).style.display !== 'none') shown++;
    });
    $('picker-lang-count').textContent =
      'Showing ' + shown + ' of ' + languages.length + ' languages · ' +
      'selected: ' + resolved.length + ' languages, about ' +
      estimatePrayers(sel, resolved) + ' prayers' +
      (sel.includeTranslit ? ', with original + transliteration'
        : sel.includeOrig ? ', with original' : '');
    // Group chips light up when the whole group is selected.
    var checkedSet = {};
    Array.from(document.querySelectorAll('#picker-langs input:checked'))
      .forEach(function (i) { checkedSet[/** @type {any} */ (i).value] = true; });
    document.querySelectorAll('#picker-groups button').forEach(function (b) {
      var g = groups.find(function (x) {
        return x.id === /** @type {any} */ (b).dataset.group;
      });
      /** @type {any} */ (b).classList.toggle('active',
        !!g && g.codes.every(function (c) { return checkedSet[c]; }));
    });
  }

  function filterLangs() {
    var q = $('picker-lang-filter').value.toLowerCase().trim();
    var min = $('picker-rich').checked
      ? parseInt($('picker-min-prayers').value, 10) : 1;
    document.querySelectorAll('#picker-langs .lang-card').forEach(function (c) {
      var card = /** @type {any} */ (c);
      var nameMatch = !q || card.dataset.name.indexOf(q) >= 0 ||
                      card.dataset.code.indexOf(q) >= 0;
      var countOk = parseInt(card.dataset.count, 10) >= min ||
                    card.querySelector('input').checked;
      card.style.display = (nameMatch && countOk) ? '' : 'none';
    });
    updateCount();
  }

  function defaultParamValue(param) {
    var ui = ((window.__uiLang || navigator.language || 'en') + '')
      .toLowerCase().split('-')[0];
    var held = languages.some(function (l) { return l.code === ui; });
    if (held && ui !== 'en') return ui;
    return param.default || 'pt';
  }
  function renderBlanks() {
    var el = $('picker-preset-blanks');
    el.innerHTML = '';
    if (!activePreset || !(activePreset.params || []).length) return;
    var tmpl = activePreset.template || activePreset.label;
    var parts = tmpl.split(/(\{\w+\})/);
    parts.forEach(function (part) {
      var m = part.match(/^\{(\w+)\}$/);
      if (!m) {
        el.appendChild(document.createTextNode(part));
        return;
      }
      var param = activePreset.params.find(function (x) {
        return x.key === m[1];
      });
      if (!param) { el.appendChild(document.createTextNode(part)); return; }
      var select = document.createElement('select');
      select.setAttribute('aria-label', param.label);
      select.style.maxWidth = 'min(22rem, 100%)';
      languages.filter(function (l) {
        return !/-translit$/.test(l.code) && l.code !== 'orig';
      }).slice().sort(function (a, b) {
        return a.name.localeCompare(b.name);
      }).forEach(function (l) {
        var o = document.createElement('option');
        o.value = l.code;
        o.textContent = l.name + ' (' + l.prayer_count + ' prayers)';
        select.appendChild(o);
      });
      select.value = presetValues[param.key];
      select.onchange = function () {
        presetValues[param.key] = select.value;
        activatePreset(false);
      };
      el.appendChild(select);
    });
  }
  function activatePreset(resetValues) {
    if (!activePreset) return;
    if (resetValues) {
      presetValues = {};
      (activePreset.params || []).forEach(function (param) {
        presetValues[param.key] = defaultParamValue(param);
      });
    }
    renderBlanks();
    applySelection(picker.applyPresetParams(
      activePreset.selection, presetValues));
    presetSnapshot = snapshotOf(currentSelection());
    refreshActiveNote();
    $('picker-preset-note').innerHTML = activePreset.download
      ? 'Ready-made download: <a href="/downloads/' +
        activePreset.download.epub.replace(/^\/downloads\//, '') + '">EPUB</a>' +
        ' · <a href="/downloads/' + activePreset.download.pdf.replace(/^\/downloads\//, '') + '">PDF</a>' +
        ' — or tweak the selection below and make your own.'
      : 'No ready-made file for this selection; make it here.';
  }

  async function init() {
    presets = await getJSON(DATA + 'prayer-book-presets.json');
    languages = await getJSON(DATA + 'languages.json');
    languages.forEach(function (l) { langNames[l.code] = l.name; });
    presetOpts = picker.presetList(presets, languages);
    var sel = $('picker-preset');
    // presetGroups drops empty categories: no orphan headers.
    picker.presetGroups(presetOpts).forEach(function (g) {
      var og = document.createElement('optgroup'); og.label = g.label;
      g.items.forEach(function (x) {
        var o = document.createElement('option');
        o.value = String(x.index); o.textContent = x.preset.label;
        og.appendChild(o);
      });
      sel.appendChild(og);
    });
    $('picker-total-langs').textContent = String(languages.length);
    // Language cards, modelled on /prayers/: name + prayer-count
    // badge in a grid, search + many-prayers tier filter, the
    // reader's language pinned first.
    var uiLang = ((window.__uiLang || 'en') + '').toLowerCase();
    var sorted = languages.slice().sort(function (a, b) {
      var rank = function (l) {
        return l.code === uiLang ? 0 : l.code === uiLang.split('-')[0] ? 1
          : l.code === 'en' ? 2 : 3;
      };
      return rank(a) - rank(b) || a.name.localeCompare(b.name);
    });
    $('picker-langs').innerHTML = sorted.map(function (l) {
      return '<label class="lang-card" data-name="' +
        (l.name + ' ' + l.code).toLowerCase().replace(/"/g, '') +
        '" data-code="' + l.code + '" data-count="' + l.prayer_count + '">' +
        '<input type="checkbox" value="' + l.code + '" hidden>' +
        '<span><span class="tick">✓ </span>' + l.name +
        ' <code style="font-size:.75em; opacity:.55">' + l.code + '</code></span>' +
        '<span class="count" dir="ltr">' + l.prayer_count + '</span></label>';
    }).join('');
    // Logical groups with counts: N languages · M prayers.
    groups = picker.languageGroups(presets, languages);
    var byCode = {};
    languages.forEach(function (l) { byCode[l.code] = l; });
    $('picker-groups').innerHTML = groups.map(function (g) {
      var prayers = g.codes.reduce(function (n, c) {
        return n + (byCode[c] ? byCode[c].prayer_count || 0 : 0);
      }, 0);
      return '<button type="button" data-group="' + g.id + '">' + g.label +
        ' <span class="count">' + g.codes.length + ' languages · ' +
        prayers + ' prayers</span></button>';
    }).join('');
    document.querySelectorAll('#picker-groups button').forEach(function (b) {
      /** @type {any} */ (b).onclick = function () {
        var g = groups.find(function (x) {
          return x.id === /** @type {any} */ (b).dataset.group;
        });
        if (!g) return;
        var inputs = Array.from(document.querySelectorAll('#picker-langs input'));
        var allOn = g.codes.every(function (c) {
          var i = inputs.find(function (x) {
            return /** @type {any} */ (x).value === c;
          });
          return i && /** @type {any} */ (i).checked;
        });
        inputs.forEach(function (i) {
          var input = /** @type {any} */ (i);
          if (g.codes.indexOf(input.value) >= 0) input.checked = !allOn;
          var card = input.closest('.lang-card');
          if (card) card.classList.toggle('selected', input.checked);
        });
        updateCount();
      };
    });
    // Categories as tickable chips (none ticked = all).
    $('picker-categories').innerHTML = (presets.categories || []).map(function (c) {
      return '<label><input type="checkbox" value="' +
        c.name.replace(/"/g, '&quot;') + '"> ' + c.name +
        ' <span style="color:var(--text-secondary)">(' + c.count + ')</span></label>';
    }).join('');
    sel.onchange = function () {
      activePreset = presetOpts[Number(sel.value)];
      activatePreset(true);
    };
    var enIdx = presetOpts.findIndex(function (p) { return p.id === 'lang:en'; });
    sel.value = String(enIdx >= 0 ? enIdx : 0);
    sel.onchange();
    document.querySelectorAll('#picker-langs input').forEach(function (i) {
      /** @type {any} */ (i).onchange = function () {
        var card = /** @type {any} */ (i).closest('.lang-card');
        if (card) card.classList.toggle('selected', /** @type {any} */ (i).checked);
        updateCount();
      };
    });
    document.querySelectorAll('#picker-categories input').forEach(function (i) {
      /** @type {any} */ (i).onchange = updateCount;
    });
    $('picker-lang-filter').oninput = filterLangs;
    $('picker-rich').onchange = function () {
      $('picker-min-prayers').disabled = !$('picker-rich').checked;
      filterLangs();
    };
    $('picker-min-prayers').onchange = filterLangs;
    $('picker-all-langs').onclick = function () {
      document.querySelectorAll('#picker-langs input').forEach(function (i) {
        var input = /** @type {any} */ (i);
        input.checked = true;
        var card = input.closest('.lang-card');
        if (card) card.classList.add('selected');
      });
      updateCount();
    };
    $('picker-no-langs').onclick = function () {
      document.querySelectorAll('#picker-langs input').forEach(function (i) {
        var input = /** @type {any} */ (i);
        input.checked = false;
        var card = input.closest('.lang-card');
        if (card) card.classList.remove('selected');
      });
      updateCount();
    };
    $('picker-translit').onchange = function () {
      if ($('picker-translit').checked) $('picker-orig').checked = true;
      updateCount();
    };
    $('picker-orig').onchange = function () {
      if (!$('picker-orig').checked) {
        $('picker-translit').checked = false;
        $('picker-underline-digraphs').checked = false;
      }
      updateCount();
    };
    $('picker-underline-digraphs').onchange = function () {
      if ($('picker-underline-digraphs').checked) {
        $('picker-translit').checked = true;
        $('picker-orig').checked = true;
      }
      updateCount();
    };
    // Collection builder controls.
    renderSources(); refreshListSelect();
    $('picker-add-book-btn').onclick = function () {
      var book = $('picker-add-book').value;
      var labels = { official: 'Official English prayer book',
        sop: 'Short Obligatory Prayer', full: 'Full prayer book',
        healing: 'Healing prayers' };
      addSource({ type: 'book', book: book, label: labels[book],
        codes: book === 'full' ? null
          : book === 'official' ? 'official'
          : book === 'sop' ? ['BH11209'] : 'category:Healing' });
    };
    $('picker-add-list-btn').onclick = function () {
      var id = $('picker-add-list').value;
      var col = savedLists().find(function (c) { return c.id === id; });
      if (!col) return;
      var codes = (col.items || []).map(function (i) { return i.code; })
        .filter(function (c) { return /^[A-Z]{2,4}[0-9]/.test(c); });
      var name = col.id === 'favorites' ? 'Favorites'
        : col.id === 'readlater' ? 'Read later' : (col.name || col.id);
      addSource({ type: 'list', label: name, codes: codes });
      $('picker-codes-note').textContent = codes.length + ' codes from ' +
        name + ((col.items || []).length > codes.length
          ? ' (' + ((col.items || []).length - codes.length) +
            ' non-prayer items skipped)' : '');
    };
    $('picker-add-codes-btn').onclick = function () {
      var text = $('picker-codes').value;
      var hw = /** @type {any} */ (window).hwCollections;
      var isProgram = /devotional\/#|https?:\/\//.test(text);
      var codes, invalid = [];
      if (hw && hw.parseList) {
        codes = hw.parseList(text).map(function (i) { return i.code; })
          .filter(function (c) { return /^[A-Z]{2,4}[0-9]/.test(c); });
      } else {
        var parsed = picker.parseCodes(text);
        codes = parsed.codes; invalid = parsed.invalid;
      }
      if (!codes.length) {
        $('picker-codes-note').textContent =
          'No prayer codes found in that text.';
        return;
      }
      addSource({ type: isProgram ? 'program' : 'codes',
        label: isProgram ? 'Devotional program' : 'Prayer codes',
        codes: codes });
      $('picker-codes-note').textContent = codes.length + ' codes added' +
        (invalid.length ? '; not codes: ' + invalid.join(', ') : '');
      $('picker-codes').value = '';
    };
    document.querySelectorAll('input[name="picker-order"]').forEach(function (i) {
      /** @type {any} */ (i).onchange = updateCount;
    });
    document.querySelectorAll('input[name="picker-groupby"], ' +
      'input[name="picker-format"]').forEach(function (i) {
      /** @type {any} */ (i).onchange = updateCount;
    });
    $('picker-native').onchange = updateCount;
    $('picker-official').onchange = updateCount;
    $('picker-save-list').onclick = function () {
      var hw = /** @type {any} */ (window).hwCollections;
      var codes = [];
      sources.forEach(function (x) {
        if (Array.isArray(x.codes)) codes = codes.concat(x.codes);
      });
      if (!hw || !codes.length) {
        $('picker-share-note').textContent =
          'Add a codes/list/program source first.';
        return;
      }
      var name = prompt('Name for this list:', 'My prayer book');
      if (!name) return;
      var col = hw.create(name);
      codes.forEach(function (c) { hw.add(col.id, { code: c }); });
      refreshListSelect();
      $('picker-share-note').textContent = 'Saved as “' + name + '”.';
    };
    $('picker-share').onclick = async function () {
      var codes = [];
      sources.forEach(function (x) {
        if (Array.isArray(x.codes)) codes = codes.concat(x.codes);
      });
      var url = location.origin + '/prayers/picker/?codes=' +
        encodeURIComponent(codes.join(','));
      try {
        await navigator.clipboard.writeText(url);
        $('picker-share-note').textContent = 'Share link copied.';
      } catch (e) {
        $('picker-share-note').textContent = url;
      }
    };
    filterLangs();
    $('picker-generate').disabled = false;
    setLog('Ready: ' + presetOpts.length + ' presets, ' +
           languages.length + ' languages. ' +
           'Pick one, tweak it, generate your book.');
    // ?autotest=lang:en&format=epub&orig=1&translit=1 — headless hook.
    var params = new URLSearchParams(location.search);
    if (params.get('codes') && !params.get('autotest')) {
      var shared = picker.parseCodes(params.get('codes'));
      if (shared.codes.length) {
        addSource({ type: 'codes', label: 'Shared prayer codes',
                    codes: shared.codes });
      }
    }
    // ?preset=<id>&myLanguage=<code> — deep link to a filled preset.
    var presetParam = params.get('preset');
    if (presetParam) {
      var pi = presetOpts.findIndex(function (p) {
        return p.id === presetParam;
      });
      if (pi >= 0) {
        sel.value = String(pi);
        activePreset = presetOpts[pi];
        activatePreset(true);
        var ml = params.get('myLanguage');
        if (ml && presetValues.myLanguage !== undefined) {
          presetValues.myLanguage = ml;
          activatePreset(false);
        }
      }
    }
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
      if (params.get('orig')) $('picker-orig').checked = true;
      if (params.get('translit')) {
        $('picker-translit').checked = true;
        $('picker-orig').checked = true;
      }
      if (params.get('codes')) {
        var parsed2 = picker.parseCodes(params.get('codes'));
        if (parsed2.codes.length) {
          addSource({ type: 'codes', label: 'Prayer codes',
                      codes: parsed2.codes });
        }
      }
      if (params.get('tweak') === 'orig') {
        $('picker-orig').checked = false;
        $('picker-translit').checked = false;
        updateCount();
      } else generate();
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
      // Companions add roughly half again (original held for
      // about half the English book; transliteration likewise).
      var effective = Math.round(estimate *
        (sel.includeTranslit ? 2 : sel.includeOrig ? 1.5 : 1));
      // Size guard, from measured render times (English, 446
      // prayers: ~7 s EPUB here; all-languages did not finish in
      // 280 s). Big selections belong to the ready-made downloads.
      if (effective > 2500) {
        setLog('That selection is about ' + estimate + ' prayers' +
          (sel.includeOrig ? ' plus originals' : '') + ' — ' +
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
      var needOfficial = sel.officialOnly || sel.orderMode === 'official' ||
        (sel.sources || []).some(function (x) { return x.codes === 'official'; });
      if (needOfficial) {
        log('Fetching the official English prayer book selection…');
        var enJson = await getJSON(DATA + 'prayers/en.json');
        sel.officialCodes = picker.bookPrayers(enJson,
          { categories: sel.categories }).map(function (p) {
            return p.phelps;
          });
        sel.officialOrder = {};
        sel.officialCodes.forEach(function (c, i) {
          sel.officialOrder[c] = i;
        });
      }
      if (sel.sources && sel.sources.length) {
        var resolvedSources = [];
        for (var si = 0; si < sel.sources.length; si++) {
          var src = sel.sources[si];
          if (src.codes === 'official') {
            resolvedSources.push({ type: src.type, label: src.label,
                                   codes: sel.officialCodes });
          } else if (typeof src.codes === 'string' &&
                     src.codes.indexOf('category:') === 0) {
            var catJson = await getJSON(DATA + 'prayers/en.json');
            var cat = src.codes.slice('category:'.length);
            resolvedSources.push({ type: src.type, label: src.label,
              codes: picker.bookPrayers(catJson, { categories: [cat] })
                .map(function (p) { return p.phelps; }) });
          } else resolvedSources.push(src);
        }
        var union = picker.resolveSources(resolvedSources,
          sel.orderMode, sel.officialOrder);
        if (!union.unrestricted) {
          sel.codeSet = union.codes;
          sel.codeOrder = union.codes;
          sel.codeOrderMap = {};
          union.codes.forEach(function (c, i) { sel.codeOrderMap[c] = i; });
          log('Collection: ' + sel.sources.length + ' source(s), ' +
              union.codes.length + ' prayers (duplicates merged).');
        } else {
          log('Collection includes the full prayer book.');
        }
      }
      var sections = await fetchSections(sel, codes);
      if (sel.codeSet) {
        var found = {};
        sections.forEach(function (sec) {
          sec.prayers.forEach(function (p) { found[p.phelps] = true; });
        });
        var unknown = sel.codeSet.filter(function (c) { return !found[c]; });
        if (unknown.length) {
          log('Not found in the chosen languages: ' + unknown.join(', '));
        }
      }
      var origByCode = null, translitFn = null;
      if (sel.includeOrig) {
        log('Fetching originals…');
        origByCode = picker.origIndex(
          await getJSON(DATA + 'prayers/orig.json'));
      }
      if (sel.includeTranslit) {
        log('Loading transliteration…');
        await new Promise(function (/** @type {(v?: any) => void} */ resolve) {
          if (/** @type {any} */ (window).__transliterateWithDict) {
            /** @type {any} */ (window).__transliterateWithDict('test', resolve);
          } else resolve();
        });
        translitFn = function (text) {
          return window.__transliterate
            ? window.__transliterate(text,
                { underlineDigraphs: !!sel.underlineDigraphs }).text : '';
        };
      }
      var meta = picker.bookMeta(sel, codes, langNames);
      var book = picker.assemble({
        sections: sections, title: meta.title, subtitle: meta.subtitle,
        lang: meta.lang, date: new Date().toISOString().slice(0, 10),
        phelpsOnly: sel.phelpsOnly,
        includeOrig: sel.includeOrig, includeTranslit: sel.includeTranslit,
        groupBy: sel.groupBy, nativeHeaders: sel.nativeHeaders,
        officialOrder: sel.officialOrder || null,
        codeOrderMap: sel.codeOrderMap || null,
        origByCode: origByCode, translitFn: translitFn
      });
      if (sel.includeOrig) {
        log('Original printed with ' + book.origCount + ' of ' +
            book.count + ' prayers (held originals only).');
      }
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
                              count: book.count, origCount: book.origCount };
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
