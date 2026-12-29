// @ts-nocheck — worker globals (importScripts, Go, inquireBook)
// come from wasm_exec.js and the wasm module, not the DOM lib.
// Prayer-book picker render worker: InQuire (WebAssembly) off the
// main thread. The wasm is stored gzip-compressed (25.9 MB raw would
// exceed the hosting per-file cap; ~6.8 MB gzipped) and served with
// Content-Encoding: gzip (static/_headers), so fetch hands us the
// decoded module. It is fetched only when the picker first renders,
// and the service worker caches it after that first use — never in
// the app shell.
//
// Message in:  {dj, format, title, subtitle, lang, identifier,
//               familyFonts: [{family, style, buf}],
//               scriptFonts: [{script, buf}]}
// Messages out: {stage} | {done, bytes, pages, ms} | {error}
// The page creates a fresh worker per generation and terminates it
// after: wasm memory never shrinks, so recycling is the release.
importScripts('/picker/wasm_exec.js');

self.onmessage = async function (e) {
  var m = e.data;
  var t0 = Date.now();
  try {
    self.postMessage({ stage: 'loading renderer (first time downloads ~7 MB)' });
    var go = new Go();
    var res = await fetch('/picker/inquire.wasm.gz');
    if (!res.ok) throw new Error('renderer download: HTTP ' + res.status);
    var buf = await res.arrayBuffer();
    var inst = await WebAssembly.instantiate(buf, go.importObject);
    go.run(inst.instance); // registers inquireBook, blocks in select{}
    self.postMessage({ stage: 'registering fonts' });
    (m.familyFonts || []).forEach(function (f) {
      inquireBook.registerFont(f.family, f.style, new Uint8Array(f.buf));
    });
    (m.scriptFonts || []).forEach(function (f) {
      inquireBook.registerScriptFont(f.script, new Uint8Array(f.buf));
    });
    self.postMessage({ stage: 'rendering ' + m.format.toUpperCase() });
    var r = inquireBook.render(m.dj, m.format, m.title, m.subtitle,
                               m.lang, m.identifier);
    if (r.error) throw new Error(r.error);
    var bytes = r.bytes;
    self.postMessage(
      { done: true, bytes: bytes.buffer, pages: r.pages, ms: Date.now() - t0 },
      [bytes.buffer]);
  } catch (err) {
    self.postMessage({ error: String((err && err.message) || err) });
  }
};
