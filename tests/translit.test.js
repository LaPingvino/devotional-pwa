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
  // Persian Hidden Words 47–50 (evening reading 2026-12-30;
  // generator output checked word by word against the held fa
  // text — ezafe, verb prefixes, embedded Arabic case endings)
  ['ای پسران آمال', 'Ay pisarán-i ámál'],
  ['جامهٴ غرور را از تن برآرید و ثوب تکبّر از بدن بیندازید',
   "Jámih-'i ghurúr rá az tan bar-áríd va thawb-i takabbur az badan biyandázíd"],
  ['در سطر سیّم از اسطر قدس که در لوح یاقوتی از قلم خفیّ ثبت شده این است',
   'Dar saṭr-i siyyum az asṭur-i quds kih dar lawḥ-i yáqútí az qalam-i khafí thabt shudih ín ast'],
  ['ای برادران', 'Ay barádarán'],
  ['با یکدیگر مدارا نمائید و از دنیا دل بردارید بعزّت افتخار منمائید و از ذلّت ننگ مدارید',
   "Bá yakdígár mudárá namá'íd va az dunyá dil bar-dáríd bi-ʻizzat iftikhar manamá'íd va az dhillat nang madáríd"],
  ['قسم بجمالم که کل را از تراب خلق نمودم و البتّه بتراب برمیگردانم',
   'Qasam bi-jamálam kih kull rá az turáb khalq namúdam va al-battih bi-turáb bar-mígardánam'],
  ['ای پسران تراب', 'Ay pisarán-i turáb'],
  ['اغنیا را از نالهٴ سحرگاهی فقرا اخبار کنید که مبادا از غفلت بهلاکت افتند و از سدرهٴ دولت بی نصیب مانند',
   "Aghniyá rá az nálih-'i saḥargáhí-yi fuqará ikhbár kuníd kih mabádá az ghaflat bi-halákat uftand va az sidrih-'i dawlat bí naṣíb mánand"],
  ['الکرم و الجود من خصالی فهنیئاً لمن تزیّن بخصالی',
   "Al-karamu va al-júdu min khiṣálí fa-haní'an li-man tazayyana bi-khiṣálí"],
  ['ای ساذج هوی', 'Ay sádhij-i hawá'],
  ['حرص را باید گذاشت و بقناعت قانع شد زیرا که لازال حریص محروم بوده و قانع محبوب و مقبول',
   'Ḥirṣ rá báyad gudhasht va bi-qináʻat qáníʻ shud zírá kih lá-zál ḥaríṣ maḥrúm búdih va qáníʻ maḥbúb va maqbúl'],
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

  // Underlined digraphs (Bahá'í print convention): configurable,
  // off by default; plain text uses combining low line U+0332,
  // HTML uses a span. Digraph = one Arabic/Persian letter
  // (sh kh gh ch zh th dh), incl. capitalised and assimilated
  // article forms; accidental s+h across a morpheme boundary
  // (tashíl, تسهيل) stays plain via the exception list.
  const U = '\u0332';
  const UNDERLINE_CASES = [
    ['شمس', `S${U}h${U}amsu`],
    ['الشمس', `As${U}h${U}-s${U}h${U}amsi`],
    ['خدا', `Kh${U}udá`.replace('Kh', `K${U}h`)],
    ['چشم', `C${U}h${U}ashm`.replace('ash', `as${U}h${U}`)],
    ['ذلیل', `Dh${U}alíl`.replace('Dh', `D${U}h`)],
    ['تسهیل', 'Tashíl'],
  ];
  test.each(UNDERLINE_CASES)('underline %s', (input, want) => {
    expect(window.__transliterate(input,
      { underlineDigraphs: true }).text).toBe(want);
  });

  test('underline off by default, byte-identical', () => {
    const input = 'الشمس و خدا';
    expect(window.__transliterate(input).text)
      .toBe(window.__transliterate(input,
        { underlineDigraphs: false }).text);
    expect(window.__transliterate(input).text).not.toContain(U);
  });

  test('underline html uses span, no combining marks', () => {
    const r = window.__transliterate('شمس',
      { underlineDigraphs: true });
    expect(r.html).toContain('<span class="dg">Sh</span>');
    expect(r.html).not.toContain(U);
  });
});
