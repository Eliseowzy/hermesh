import { useMemo } from "react";
import type { DocxAsyncEditorProps, DocxEditorRef } from "@betteroffice/docx-react";
import type { PptxPluginSnapshot, PptxPluginContext, PptxAsyncEditorApi } from "@betteroffice/pptx-react";
import { lazy } from "react";
import type { XlsxAsyncEditorProps } from "@betteroffice/xlsx-react";
import type { OfficeCollaboration } from "./officeReplica";

export type Exporter = { save(): Promise<ArrayBuffer | Uint8Array | null> }
  & Partial<Pick<DocxEditorRef, "readSelectionInfo" | "onSelectionChange" | "scrollToChange" | "scrollToParagraph"> & Pick<PptxAsyncEditorApi, "goToSlide">>;
export type EditorProps = Pick<DocxAsyncEditorProps, "onOpen" | "onSaveRequest" | "onSaveAsRequest"> & {
  onCommentAdd?: DocxAsyncEditorProps["onCommentAdd"];
  onSlide?: (value: PptxPluginSnapshot["selection"]) => void;
  collaboration?: OfficeCollaboration;
  file: Uint8Array;
  fileName: string;
  readOnly: boolean;
  onReady?: (api: Exporter) => void;
  onDocumentChange?: () => void;
  downloadOnSave: boolean;
};

// Hermesh sets the page language at startup. English is built into each editor.
async function locale<T>(loaders: Record<string, () => Promise<{ default: T }>>) {
  const load = loaders[document.documentElement.lang];
  return (await load?.())?.default;
}

export const Word = lazy(async () => {
  const [{ DocxEditor }, { officeFonts }, i18n] = await Promise.all([
    import("@betteroffice/docx-react"),
    import("./officeFonts"),
    locale({
      de: () => import("@betteroffice/docx-i18n/de"),
      ja: () => import("@betteroffice/docx-i18n/ja"),
      ko: () => import("@betteroffice/docx-i18n/ko"),
      "zh-CN": () => import("@betteroffice/docx-i18n/zh-CN"),
    }),
    import("@betteroffice/docx-react/styles.css"),
  ]);
  const provider = officeFonts(window.hermesh?.officeFont);
  return { default: (props: EditorProps) => <DocxEditor {...props} i18n={i18n} measurementFontProvider={provider} /> };
});

export const Sheet = lazy(async () => {
  const [{ XlsxEditor }, { officeFonts }, i18n] = await Promise.all([
    import("@betteroffice/xlsx-react"),
    import("./officeFonts"),
    locale({
      de: () => import("@betteroffice/xlsx-i18n/de"),
      ja: () => import("@betteroffice/xlsx-i18n/ja"),
      ko: () => import("@betteroffice/xlsx-i18n/ko"),
      "zh-CN": () => import("@betteroffice/xlsx-i18n/zh-CN"),
    }),
  ]);
  const provider = officeFonts(window.hermesh?.officeFont);
  return { default: (props: XlsxAsyncEditorProps) => <XlsxEditor {...props} i18n={i18n} fontSource={provider} /> };
});

export const Slides = lazy(async () => {
  const [{ PptxEditor, definePptxPlugin }, { officeFonts }, i18n, font] = await Promise.all([
    import("@betteroffice/pptx-react"),
    import("./officeFonts"),
    locale({
      de: () => import("@betteroffice/pptx-i18n/de"),
      ja: () => import("@betteroffice/pptx-i18n/ja"),
      ko: () => import("@betteroffice/pptx-i18n/ko"),
      "zh-CN": () => import("@betteroffice/pptx-i18n/zh-CN"),
    }),
    import("../../../../../her/crates/her-slide/fonts/Carlito-Regular.ttf?url"),
  ]);
  const provider = officeFonts(window.hermesh?.officeFont, "powerpoint");
  const data = new Uint8Array(await (await fetch(font.default)).arrayBuffer());
  const fonts = [{ family: "Carlito", data }];
  return { default: function Presentation({ onSlide, ...props }: EditorProps) {
    const plugins = useMemo(() => {
      if (!onSlide) return;
      const update = ({ snapshot }: PptxPluginContext<null>) => onSlide(snapshot.selection);
      return [definePptxPlugin({ id: "hermesh.slide", createState: () => null, initialize: update, onEvent: update })];
    }, [onSlide]);
    return <PptxEditor {...props} plugins={plugins} i18n={i18n} fontSource={provider} fonts={fonts} />;
  } };
});
