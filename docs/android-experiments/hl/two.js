(function(){ const S = JSON.parse(readFile(ROOT + '/samples.json')); for (const l of ['html','tsx','markdown']) print(l + '\t' + Highlighter.highlight(S.own[l], l)); })();
