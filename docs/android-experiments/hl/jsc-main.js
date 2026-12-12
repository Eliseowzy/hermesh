var ROOT = arguments[0];
globalThis.readLanguage = (id) => readFile(ROOT + '/langs/' + id + '.json');
load(ROOT + '/highlighter.js');
load(arguments[1]);
