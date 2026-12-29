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
