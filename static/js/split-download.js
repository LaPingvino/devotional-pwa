// Split-and-recombine downloads.
//
// A book too large for one hosted file (Cloudflare Pages caps a file
// at 25 MiB; the fully merged all-languages PDF is far past it) is
// stored as byte parts plus a manifest:
//   /downloads/prayers_all.pdf.part1, .part2, …
//   /downloads/prayers_all.pdf.manifest.json
// On download we fetch the parts, verify size (and SHA-256 where
// crypto.subtle is available), and concatenate them into one Blob —
// byte-identical to the rendered PDF. No PDF parsing involved.
//
// Markup contract (layouts/prayers/list.html):
//   <a data-split-download="/downloads/prayers_all.pdf.manifest.json">
//   <span data-split-status></span>   progress / error text
//   <span data-split-parts></span>    plain part links (fallback)
(function () {
  'use strict';

  function fmtMB(bytes) {
    return (bytes / 1048576).toFixed(1) + ' MB';
  }

  async function sha256Hex(buffer) {
    if (!window.crypto || !crypto.subtle) return null;
    // Bounded: a checksum must never hang the download; size is
    // always verified, hash is verified when it answers promptly.
    var digest = await Promise.race([
      crypto.subtle.digest('SHA-256', buffer),
      new Promise(function (resolve) { setTimeout(function () { resolve(null); }, 10000); })
    ]);
    if (!digest) return null;
    return Array.from(new Uint8Array(digest))
      .map(function (b) { return b.toString(16).padStart(2, '0'); })
      .join('');
  }

  async function fetchPart(url, expectedSize, onProgress) {
    var res = await fetch(url);
    if (!res.ok) throw new Error(url + ': HTTP ' + res.status);
    if (!res.body || !res.body.getReader) {
      var buf = await res.arrayBuffer();
      onProgress(buf.byteLength);
      return buf;
    }
    var reader = res.body.getReader();
    var chunks = [];
    var received = 0;
    for (;;) {
      var step = await reader.read();
      if (step.done) break;
      chunks.push(step.value);
      received += step.value.byteLength;
      onProgress(step.value.byteLength);
    }
    if (expectedSize && received !== expectedSize) {
      throw new Error(url + ': got ' + received + ' bytes, expected ' + expectedSize);
    }
    var out = new Uint8Array(received);
    var off = 0;
    chunks.forEach(function (c) { out.set(c, off); off += c.byteLength; });
    return out.buffer;
  }

  async function download(manifestUrl, statusEl) {
    var manRes = await fetch(manifestUrl);
    if (!manRes.ok) throw new Error('manifest: HTTP ' + manRes.status);
    var man = await manRes.json();
    var base = manifestUrl.replace(/[^/]*$/, '');
    var done = 0;
    function progress(n) {
      done += n;
      if (statusEl) {
        statusEl.textContent = 'Downloading ' + fmtMB(done) + ' of ' +
          fmtMB(man.totalSize) + '…';
      }
    }
    // Parts in parallel; order preserved by Promise.all.
    var buffers = await Promise.all(man.parts.map(function (part) {
      return fetchPart(base + part.file, part.size, progress);
    }));
    for (var i = 0; i < man.parts.length; i++) {
      var hex = await sha256Hex(buffers[i]);
      if (hex && man.parts[i].sha256 && hex !== man.parts[i].sha256) {
        throw new Error(man.parts[i].file + ': checksum mismatch');
      }
    }
    var blob = new Blob(buffers, { type: 'application/pdf' });
    if (blob.size !== man.totalSize) {
      throw new Error('reassembled ' + blob.size + ' bytes, expected ' + man.totalSize);
    }
    var url = URL.createObjectURL(blob);
    var a = document.createElement('a');
    a.href = url;
    a.download = man.filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(function () { URL.revokeObjectURL(url); }, 60000);
    if (statusEl) statusEl.textContent = '';
  }

  function init() {
    document.querySelectorAll('[data-split-download]').forEach(function (link) {
      var manifestUrl = link.getAttribute('data-split-download');
      var statusEl = document.querySelector('[data-split-status]');
      var partsEl = document.querySelector('[data-split-parts]');
      // Plain part links as the no-JS / failure fallback, filled from
      // the manifest so the count is never hard-coded in the page.
      fetch(manifestUrl).then(function (r) { return r.json(); }).then(function (man) {
        var base = manifestUrl.replace(/[^/]*$/, '');
        if (partsEl) {
          partsEl.innerHTML = man.parts.map(function (part, i) {
            return '<a href="' + base + part.file + '" download>part ' +
              (i + 1) + '</a>';
          }).join(' · ');
        }
        link.textContent = link.textContent.replace(/\s*\([^)]*\)\s*$/, '') +
          ' (' + fmtMB(man.totalSize) + ')';
      }).catch(function () { /* link still tries on click */ });

      link.addEventListener('click', function (e) {
        e.preventDefault();
        if (statusEl) statusEl.textContent = 'Preparing download…';
        download(manifestUrl, statusEl).catch(function (err) {
          if (statusEl) {
            statusEl.textContent = 'Download failed (' + err.message +
              '). You can fetch the parts below and join them in order.';
          }
        });
      });
    });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
