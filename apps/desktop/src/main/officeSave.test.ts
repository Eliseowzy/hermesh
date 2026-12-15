import assert from "node:assert/strict";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { saveOfficeCopy } from "./officeSave.ts";

for (const ext of ["docx", "pptx", "xlsx"]) {
  test(`${ext} save remembers only the last successful choice for this document`, async t => {
    const dir = await fs.mkdtemp(path.join(os.tmpdir(), "office-save-"));
    t.after(() => fs.rm(dir, { recursive: true, force: true }));
    const name = `a.${ext}`;
    const first = path.join(dir, name);
    const second = path.join(dir, `b.${ext}`);
    const targets = new Map<string, string>();
    const prompts: string[] = [];
    let choice: string | null = null;
    const pick = async (suggested: string) => {
      prompts.push(suggested);
      return choice;
    };
    const save = (byte: number, as = false) => saveOfficeCopy(targets, pick, "../" + name, Uint8Array.of(byte), "editor", as);
    assert.equal(await save(0), null);
    choice = first;
    assert.equal(await save(1), name);
    choice = null;
    assert.equal(await save(2, true), null);
    await save(3);
    assert.deepEqual(prompts, [name, name, first]);
    assert.deepEqual(await fs.readFile(first), Buffer.of(3));
    choice = second;
    await save(4, true);
    choice = path.join(dir, "missing", name);
    await assert.rejects(save(5, true));
    await save(6);
    assert.deepEqual(await fs.readFile(first), Buffer.of(3));
    assert.deepEqual(await fs.readFile(second), Buffer.of(6));
    choice = null;
    assert.equal(await saveOfficeCopy(targets, pick, name, Uint8Array.of(7), "other"), null);
    assert.equal(await saveOfficeCopy(targets, pick, name, Uint8Array.of(8)), null);
    assert.deepEqual([...targets], [["editor", second]]);
  });
}
