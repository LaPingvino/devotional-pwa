// Transliteration tests: held-corpus prayer phrases, Bahá'í
// orthography. Expectations verified against published forms
// (short obligatory prayer etc.), not generated unchecked.
const fs = require('fs');
const path = require('path');

const CASES = [
  ['إِلهِي إِلهِي', 'Iláhí Iláhí'],
  ['أشهد يا إلهي بأنّك خلقتني لعرفانك وعبادتك',
   "Ashhadu yá Iláhí bi-annaka khalaqtaní li-ʻirfánika wa-ʻibádatika"],
  ['لا إله إلا أنت المهيمن القيّوم', 'Lá iláha illá anta al-Muhaymin al-Qayyúm'],
  ['بسم الله الرحمن الرحیم', "Bismi'lláh ar-Raḥmán ar-Raḥím"],
  ['والله', "Wa'lláh"],
  ['الحمد لله رب العالمین', "Al-Ḥamd li'lláh rabb al-ʻÁlamín"],
  ['دوستانت را از بحر کرمت محروم منما', 'Dústánat rá az baḥr karamat maḥrúm manamá'],
  ['ای خدای مهربان', 'Ay Khudáy-i mihrabán'],
  ['قل هو الله احد', "Qul huwa'lláh aḥad"],
  ['یا من فی قبضته ملکوت کل شیء', "Yá man fí qabḍatihi malakút kull shay'"],
  ['به استقامت تمام', 'Bih istiqámat tamám'],
  ['توئی قادر و توانا', "Tú'í qádir va taváná"],
  // Persian Hidden Words 44 (current readings pointer)
  ['ای رفیق عرشی', 'Ay rafíq ʻarshí'],
  ['بد مشنو و بد مبین و خود را ذلیل مکن',
   'Bad mashnaw va bad mabín va khud rá dhalíl makun'],
];

describe('translit.js', () => {
  beforeAll((done) => {
    global.fetch = (u) => Promise.resolve({
      json: () => Promise.resolve(JSON.parse(
        fs.readFileSync(path.join(__dirname, '..', 'static', u), 'utf8'))),
    });
    eval(fs.readFileSync(
      path.join(__dirname, '..', 'static/js/translit.js'), 'utf8'));
    window.__transliterateWithDict('test', () => done());
  });

  test.each(CASES)('%s', (input, want) => {
    expect(window.__transliterate(input).text).toBe(want);
  });
});
