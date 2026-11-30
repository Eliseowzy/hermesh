import { useEffect, useRef, type KeyboardEvent, type Ref } from "react";
import { $createParagraphNode, $getRoot, $getSelection, $setSelection, CLEAR_HISTORY_COMMAND, COMMAND_PRIORITY_HIGH, KEY_ENTER_COMMAND, SKIP_DOM_SELECTION_TAG } from "lexical";
import { LexicalComposer } from "@lexical/react/LexicalComposer";
import { useLexicalComposerContext } from "@lexical/react/LexicalComposerContext";
import { ContentEditable } from "@lexical/react/LexicalContentEditable";
import { LexicalErrorBoundary } from "@lexical/react/LexicalErrorBoundary";
import { HistoryPlugin } from "@lexical/react/LexicalHistoryPlugin";
import { OnChangePlugin } from "@lexical/react/LexicalOnChangePlugin";
import { PlainTextPlugin } from "@lexical/react/LexicalPlainTextPlugin";

/**
 * The text of a composer (Her's and a session's): a Lexical editor, so that the box can hold more than characters
 * later (a mention, a file as a chip). For now it is plain text and used as a textarea is: `value` in, `onChange`
 * out, growing with what is written. `onKeyDown` sees a key before the editor does; a key it prevents, the editor
 * leaves alone.
 */
export function ComposerInput({ ref, value, onChange, onKeyDown, placeholder, label, disabled = false, testId }: {
  /** The editable element: `focus()` puts the caret back where it was, or at the end of words put there since. */
  ref?: Ref<HTMLDivElement>;
  value: string;
  onChange: (v: string) => void;
  onKeyDown?: (e: KeyboardEvent<HTMLDivElement>) => void;
  placeholder: string;
  label: string;
  disabled?: boolean;
  testId?: string;
}) {
  return (
    <LexicalComposer initialConfig={{ namespace: "composer", editable: !disabled, editorState: () => $setText(value, false), onError: (e) => console.error(e) }}>
      <div className="cmp-ed">
        <PlainTextPlugin
          contentEditable={
            <ContentEditable
              ref={ref}
              className="cmp-in"
              aria-label={label}
              aria-disabled={disabled || undefined}
              aria-placeholder={placeholder}
              placeholder={<div className="cmp-ph" aria-hidden="true">{placeholder}</div>}
              spellCheck={false}
              data-testid={testId}
              onKeyDownCapture={onKeyDown}
            />
          }
          ErrorBoundary={LexicalErrorBoundary}
        />
      </div>
      <HistoryPlugin />
      <Value value={value} onChange={onChange} disabled={disabled} />
    </LexicalComposer>
  );
}

/** The editor's text as these words, the caret after them; without `caret` it has none yet (one would take the focus as the box appears). */
function $setText(text: string, caret = true) {
  const paragraph = $createParagraphNode();
  $getRoot().clear().append(paragraph);
  paragraph.select().insertRawText(text);
  if (!caret) $setSelection(null);
}

/** Keeps the editor and `value` the same, and its keys and focus a textarea's. */
function Value({ value, onChange, disabled }: { value: string; onChange: (v: string) => void; disabled: boolean }) {
  const [editor] = useLexicalComposerContext();
  /** The words the editor holds. */
  const held = useRef(value);
  useEffect(() => editor.setEditable(!disabled), [editor, disabled]);
  // Words put there from outside (sent and emptied, a draft, a file of pasted words back as words). Not focused, the
  // editor's selection stays out of the page's, or it would take the focus; undo does not go back past them.
  useEffect(() => {
    if (value === held.current) return;
    held.current = value;
    const focused = editor.getRootElement()?.contains(document.activeElement) ?? false;
    editor.update(() => $setText(value), focused ? undefined : { tag: SKIP_DOM_SELECTION_TAG });
    editor.dispatchCommand(CLEAR_HISTORY_COMMAND, undefined);
  }, [editor, value]);
  useEffect(() => {
    // ↩ the composer took (Send), or with ⌘ or Ctrl (an approval's, Steer): no line break.
    const enter = editor.registerCommand(KEY_ENTER_COMMAND, (e) => e !== null && (e.defaultPrevented || e.metaKey || e.ctrlKey), COMMAND_PRIORITY_HIGH);
    // Focused by the app or the keyboard (not a click, which puts the caret itself): the caret where the editor has it.
    let pointer = false;
    const down = () => {
      pointer = true;
      requestAnimationFrame(() => (pointer = false));
    };
    const focus = () => {
      if (pointer) return;
      editor.update(() => {
        const selection = $getSelection();
        if (selection) selection.dirty = true;
        else $getRoot().selectEnd();
      });
    };
    const listen = editor.registerRootListener((root, was) => {
      was?.removeEventListener("pointerdown", down, true);
      was?.removeEventListener("focus", focus);
      root?.addEventListener("pointerdown", down, true);
      root?.addEventListener("focus", focus);
    });
    return () => {
      enter();
      listen();
    };
  }, [editor]);
  return (
    <OnChangePlugin
      ignoreSelectionChange
      onChange={(state) => {
        const text = state.read(() => $getRoot().getTextContent());
        if (text === held.current) return;
        held.current = text;
        onChange(text);
      }}
    />
  );
}
