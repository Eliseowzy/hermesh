(function(){ const S = JSON.parse(readFile(ROOT + '/samples.json'));
  const time = (label, code, lang) => { const t = Date.now(); let r; try { r = Highlighter.highlight(code, lang); } catch (e) { r = 'ERR ' + e.message; } print(label + ': ' + (Date.now() - t) + ' ms' + (String(r).startsWith('ERR') ? ' ' + r : '')); };
  const fill = (s, n) => { let o = ''; while (o.length < n) o += s; return o.slice(0, n); };
  const oneLine = (lang) => S.own[lang].replace(/\s*\n\s*/g, ' ');
  for (const l of ['javascript', 'typescript', 'html', 'css', 'json', 'cpp', 'markdown', 'racket', 'wolfram', 'stata']) { Highlighter.highlight('x', l); time('one 10,000-character line, ' + l, fill(oneLine(l) + ' ', 10000), l); }
  for (const l of ['typescript', 'cpp', 'racket', 'wolfram']) time('200 KiB file, ' + l, fill(S.own[l] + '\n', 200 * 1024), l);
})();
