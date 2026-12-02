// Native right-click Edit menu items for editable inputs (including password fields)
// and selected text across all Electron windows (main, settings, Her console, previews).

export type EditContextAction = "cut" | "copy" | "paste" | "selectAll";

export type EditContextEntry = { action: EditContextAction; enabled: boolean } | "separator";

export type EditContextParams = {
  isEditable: boolean;
  selectionText: string;
  editFlags: {
    canCut: boolean;
    canCopy: boolean;
    canPaste: boolean;
    canSelectAll: boolean;
  };
};

/** Context-menu items for a right-click that the page did not handle itself, or empty when nothing applies. */
export function editContextItems(params: EditContextParams): EditContextEntry[] {
  if (params.isEditable) {
    return [
      { action: "cut", enabled: params.editFlags.canCut },
      { action: "copy", enabled: params.editFlags.canCopy },
      { action: "paste", enabled: params.editFlags.canPaste },
      "separator",
      { action: "selectAll", enabled: params.editFlags.canSelectAll },
    ];
  }
  if (params.selectionText.trim() !== "") {
    return [{ action: "copy", enabled: params.editFlags.canCopy }];
  }
  return [];
}
