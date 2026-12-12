(function(){ const S = JSON.parse(readFile(ROOT + '/samples.json'));
  const big = (S.own.typescript + '\n').repeat(40); // ~240 lines of TypeScript
  let t = Date.now(); Highlighter.highlight(S.own.typescript, 'typescript'); const cold = Date.now() - t;
  t = Date.now(); Highlighter.highlight(big, 'typescript'); const warm = Date.now() - t;
  t = Date.now(); for (const l of ['python','go','swift','bash','json','rust']) Highlighter.highlight((S.own[l] + '\n').repeat(10), l); const six = Date.now() - t;
  print('#perf ts cold(load grammar + 6 lines)=' + cold + 'ms  ts 240 lines=' + warm + 'ms  six other languages (load + ~70 lines each)=' + six + 'ms'); })();
