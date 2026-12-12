globalThis.ROOT = scriptArgs[1];
globalThis.readFile = (p) => std.loadFile(p);
globalThis.readLanguage = (id) => std.loadFile(ROOT + '/langs/' + id + '.json');
std.evalScript(std.loadFile(ROOT + '/highlighter.js'));
std.evalScript(std.loadFile(scriptArgs[2]));
