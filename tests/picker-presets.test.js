// Preset fill-in-the-blank parameters: $myLanguage substitution.
const picker = require('../static/js/picker.js');
const presets = require('../static/data/prayer-book-presets.json');

test('my-language presets carry a language blank', () => {
  const withParams = presets.presets.filter((p) => p.params);
  expect(withParams.map((p) => p.id)).toEqual([
    'official-my-en-orig',
    'official-my-en-orig-translit',
    'my-orig-translit',
    'healing-my-en-orig',
  ]);
  withParams.forEach((p) => {
    expect(p.template).toContain('{myLanguage}');
    expect(p.selection.languages).toContain('$myLanguage');
  });
});

test('applyPresetParams substitutes and dedupes, preset untouched', () => {
  const p = presets.presets.find((x) => x.id === 'official-my-en-orig');
  expect(picker.applyPresetParams(p.selection, { myLanguage: 'nl' }).languages)
    .toEqual(['nl', 'en']);
  expect(picker.applyPresetParams(p.selection, { myLanguage: 'en' }).languages)
    .toEqual(['en']);
  expect(p.selection.languages).toEqual(['$myLanguage', 'en']);
});

test('presetList carries template and params to the page', () => {
  const list = picker.presetList(presets, []);
  const p = list.find((x) => x.id === 'my-orig-translit');
  expect(p.template).toContain('{myLanguage}');
  expect(p.params[0].key).toBe('myLanguage');
});

test('presetGroups drops empty categories, no orphan header', () => {
  // Current data: recipes only, no lang: presets, so the
  // "Per language" category must not render at all.
  const groups = picker.presetGroups(picker.presetList(presets, []));
  expect(groups.map((g) => g.label)).toEqual(['Current downloads']);
  groups.forEach((g) => expect(g.items.length).toBeGreaterThan(0));
  // Indexes still point into the flat preset list.
  const flat = picker.presetList(presets, []);
  groups[0].items.forEach((x) => expect(flat[x.index]).toBe(x.preset));
  // A lang: preset brings its category back; empty input, no groups.
  const mixed = picker.presetGroups([{ id: 'a' }, { id: 'lang:nl' }]);
  expect(mixed.map((g) => g.label))
    .toEqual(['Current downloads', 'Per language']);
  expect(picker.presetGroups([])).toEqual([]);
});

test('languageGroups drops groups with no languages', () => {
  const groups = picker.languageGroups(
    { scriptFamilies: { other: [] } },
    [{ code: 'en', prayer_count: 3 }]);
  expect(groups.every((g) => g.codes.length > 0)).toBe(true);
  expect(groups.map((g) => g.id)).not.toContain('rtl');
});
