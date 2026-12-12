// Engine-neutral driver. Needs globals: readFile(path), print(str), ROOT, and Highlighter loaded.
(function () {
  function h(s) { let a = 0x811c9dc5; for (let i = 0; i < s.length; i++) { a ^= s.charCodeAt(i); a = Math.imul(a, 0x01000193) >>> 0; } return a.toString(16); }
  const cap = (f) => { try { f(); return 1; } catch (e) { return 0; } };
  print('#caps v=' + cap(() => new RegExp('[[]]', 'v')) + ' modifiers=' + cap(() => new RegExp('(?i:a)')) + ' lookbehind=' + cap(() => new RegExp('(?<=a)b')) + ' dupnames=' + cap(() => new RegExp('(?<a>x)|(?<a>y)')) + ' d=' + cap(() => new RegExp('a', 'd')));
  const S = JSON.parse(readFile(ROOT + '/samples.json')), ids = JSON.parse(readFile(ROOT + '/ids.json'));
  const t0 = Date.now();
  for (const id of ids) {
    let a, b;
    try { a = Highlighter.highlight(S.own[id] !== undefined ? S.own[id] : S.poly.slice(0, 600), id); } catch (e) { a = 'ERR ' + e.message; }
    try { b = Highlighter.highlight(S.poly, id); } catch (e) { b = 'ERR ' + e.message; }
    print(id + '\t' + (String(a).startsWith('ERR') ? a : h(String(a))) + '\t' + (String(b).startsWith('ERR') ? b : h(String(b))));
  }
  print('#ms ' + (Date.now() - t0));
})();
