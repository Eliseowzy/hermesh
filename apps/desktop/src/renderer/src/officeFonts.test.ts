import assert from "node:assert/strict";
import { test } from "node:test";
import { fontAssetUrls } from "@betteroffice/fonts";
import { officeFonts } from "./officeFonts.ts";

test("Office asks for the installed family and style before a bundled substitute", async () => {
  const provider = officeFonts(async (family, bold, italic) => {
    assert.deepEqual([family, bold, italic], ["仿宋", true, false]);
    return Uint8Array.of(9, 1, 2, 9).subarray(1, 3);
  });
  const face = await provider.resolve("仿宋", true, false)!();
  assert.deepEqual(new Uint8Array(face), Uint8Array.of(1, 2));
});

test("Office substitutes local CJK fonts by region and style when the named face is missing", async () => {
  for (const [requested, replacement] of [
    ["仿宋_GB2312", "STFangsong"], ["宋体", "Songti SC"], ["微软雅黑", "PingFang SC"],
    ["新細明體", "Songti TC"], ["MS Mincho", "Hiragino Mincho ProN"], ["MS Gothic", "Hiragino Sans W6"], ["바탕", "Batang"],
  ]) {
    const names: string[] = [];
    const provider = officeFonts(async (name, bold, italic) => {
      names.push(name);
      return name === replacement && bold && !italic ? Uint8Array.of(42) : null;
    });
    const face = await provider.resolve(requested, true, false)!();
    assert.equal(names[0], requested);
    assert.equal(face.byteLength, 1, requested);
  }
});

test("Mixed text uses one installed coverage face per script across different font families", async () => {
  const provider = officeFonts(async name => {
    const id = ["Microsoft YaHei", "PingFang TC", "Noto Sans CJK JP", "Apple SD Gothic Neo"].indexOf(name);
    return id < 0 ? null : Uint8Array.of(id);
  });
  for (const [id, script] of (["cjk-sc", "cjk-tc", "cjk-jp", "cjk-kr"] as const).entries()) {
    const load = provider.resolveScriptFallback(script, false, false, "Calibri")!;
    assert.equal(load, provider.resolveScriptFallback(script, false, false, "함초롬바탕"));
    assert.notEqual(load, provider.resolveScriptFallback(script, true, false));
    assert.deepEqual(new Uint8Array(await load()), Uint8Array.of(id));
  }
});

test("Office keeps offline Latin metrics without installing the CJK add-on", async () => {
  assert.equal(await fontAssetUrls("cjk"), undefined);
  const bundled = officeFonts();
  const missing = officeFonts(async () => null);
  const offline = officeFonts(async () => { throw new Error("unavailable"); });
  const expected = await bundled.resolve("Times New Roman", false, false)!();
  assert.deepEqual(await missing.resolve("仿宋", false, false)!(), expected);
  assert.deepEqual(await offline.resolve("Calibri", true, false)!(), await bundled.resolve("Calibri", true, false)!());
  const fallback = await bundled.resolveLastResort("NoSuchFont", false, false, "word")();
  assert.deepEqual(await missing.resolve("NoSuchFont", false, false)!(), fallback);
});

test("Slides uses the PowerPoint fallback when the requested font is missing", async () => {
  const slides = officeFonts(async () => null, "powerpoint");
  const expected = await officeFonts().resolveLastResort("NoSuchFont", true, false, "powerpoint")();
  assert.deepEqual(await slides.resolve("NoSuchFont", true, false)!(), expected);
});
