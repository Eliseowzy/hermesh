import assert from "node:assert/strict";
import { test } from "node:test";
import { officeFonts } from "./officeFonts.ts";

test("Office asks for the installed family and style before a bundled substitute", async () => {
  const provider = officeFonts(async (family, bold, italic) => {
    assert.deepEqual([family, bold, italic], ["仿宋", true, false]);
    return Uint8Array.of(9, 1, 2, 9).subarray(1, 3);
  });
  const face = await provider.resolve("仿宋", true, false)!();
  assert.deepEqual(new Uint8Array(face), Uint8Array.of(1, 2));
});

test("Office can measure missing fonts offline even if the local worker is unavailable", async () => {
  const bundled = officeFonts();
  const missing = officeFonts(async () => null);
  const offline = officeFonts(async () => { throw new Error("unavailable"); });
  const expected = await bundled.resolve("仿宋", false, false)!();
  assert.equal(new TextDecoder().decode(expected.slice(0, 4)), "OTTO");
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
