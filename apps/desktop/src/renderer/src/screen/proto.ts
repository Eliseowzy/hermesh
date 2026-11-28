import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { InputSchema, MouseButton, NamedKey, Paste, ScreenEventSchema, type ScreenEvent } from "@hermesh/proto/screen";
import type { MappedKeyAction } from "./input";

export { Paste };

export function encodeMove(x: number, y: number): Uint8Array {
  return toBinary(InputSchema, create(InputSchema, { event: { case: "move", value: { x, y } } }));
}

export function encodeButton(x: number, y: number, button: "left" | "right", down: boolean, clicks: number): Uint8Array {
  return toBinary(
    InputSchema,
    create(InputSchema, {
      event: {
        case: "button",
        value: {
          x,
          y,
          button: button === "right" ? MouseButton.RIGHT : MouseButton.LEFT,
          down,
          clicks: Math.max(1, clicks),
        },
      },
    }),
  );
}

export function encodeWheel(x: number, y: number, dx: number, dy: number): Uint8Array {
  return toBinary(InputSchema, create(InputSchema, { event: { case: "wheel", value: { x, y, dx, dy } } }));
}

export function encodeText(text: string): Uint8Array {
  return toBinary(InputSchema, create(InputSchema, { event: { case: "text", value: { text } } }));
}

export function encodeClipboard(text: string, paste: Paste = Paste.APP): Uint8Array {
  return toBinary(InputSchema, create(InputSchema, { event: { case: "clipboard", value: { text: text.slice(0, 60_000), paste } } }));
}

export function encodeShowPointer(shown: boolean): Uint8Array {
  return toBinary(InputSchema, create(InputSchema, { event: { case: "showPointer", value: { shown } } }));
}

export function encodeKeyAction(action: Exclude<MappedKeyAction, { kind: "paste" }>): Uint8Array {
  if (action.kind === "text") return encodeText(action.text);
  return toBinary(
    InputSchema,
    create(InputSchema, {
      event: {
        case: "key",
        value: {
          key: (action.key ?? NamedKey.UNSPECIFIED) as NamedKey,
          character: action.character ?? "",
          command: action.command,
          option: action.option,
          control: action.control,
          shift: action.shift,
        },
      },
    }),
  );
}

export function decodeScreenEvent(bytes: Uint8Array): ScreenEvent {
  return fromBinary(ScreenEventSchema, bytes);
}
