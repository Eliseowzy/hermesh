import assert from "node:assert/strict";
import test from "node:test";
import { editContextItems } from "./editMenu.ts";

test("empty password field offers enabled Paste and disabled Cut/Copy/Select All", () => {
  assert.deepEqual(
    editContextItems({
      isEditable: true,
      selectionText: "",
      editFlags: { canCut: false, canCopy: false, canPaste: true, canSelectAll: false },
    }),
    [
      { action: "cut", enabled: false },
      { action: "copy", enabled: false },
      { action: "paste", enabled: true },
      "separator",
      { action: "selectAll", enabled: false },
    ],
  );
});

test("filled password field enables Paste and Select All while keeping Cut/Copy disabled", () => {
  assert.deepEqual(
    editContextItems({
      isEditable: true,
      selectionText: "",
      editFlags: { canCut: false, canCopy: false, canPaste: true, canSelectAll: true },
    }),
    [
      { action: "cut", enabled: false },
      { action: "copy", enabled: false },
      { action: "paste", enabled: true },
      "separator",
      { action: "selectAll", enabled: true },
    ],
  );
});

test("non-editable selected text offers Copy only, and blank selection shows nothing", () => {
  assert.deepEqual(
    editContextItems({
      isEditable: false,
      selectionText: "hello",
      editFlags: { canCut: false, canCopy: true, canPaste: false, canSelectAll: true },
    }),
    [{ action: "copy", enabled: true }],
  );
  assert.deepEqual(
    editContextItems({
      isEditable: false,
      selectionText: "   ",
      editFlags: { canCut: false, canCopy: false, canPaste: false, canSelectAll: false },
    }),
    [],
  );
});
