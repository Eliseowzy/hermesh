import { useContext, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { FileRef } from "@hermesh/her-client";
import { FileRefKind } from "@hermesh/proto/session";
import { FileIcon } from "../../icons";
import { useStoreRef } from "../../store";
import { FilesHomeContext, FilesRunContext, outsideText, useFileInfo } from "./files";
import { ReplyImagesContext } from "./images";
import { fileMenu, openSessionFile, openSessionFolder } from "./open";
import { plainlyOutside } from "./paths";

/**
 * A file or folder a reply points at, as an inline tag: its icon, name and
 * lines; a click opens it, a secondary click offers the rest. From inline code it shows only once
 * the machine says the path is there (outside the session's folder, only on this computer); from a link it shows anyway, grey when there is nothing there
 * or it is outside the session's folder.
 */
export function FileTag({ target, code, children }: { target: FileRef; code?: string; children?: ReactNode }) {
  const { t } = useTranslation("session");
  const stRef = useStoreRef();
  const home = useContext(FilesHomeContext);
  const run = useContext(FilesRunContext);
  const replyImages = useContext(ReplyImagesContext);
  const info = useFileInfo(target.path);
  const found = info?.kind === FileRefKind.FILE || info?.kind === FileRefKind.FOLDER;
  const outside = info?.kind === FileRefKind.OUTSIDE;
  const there = found || (outside && home?.outsideChecked && plainlyOutside(info.path));
  if (!home || (code !== undefined && !there)) return code !== undefined ? <code>{code}</code> : <span>{children}</span>;
  const missing = info?.kind === FileRefKind.MISSING;
  const folder = info ? info.kind === FileRefKind.FOLDER : /[\\/]$/.test(target.path);
  const path = info && !outside && !missing ? info.path : target.path;
  const file = { session: home.session, run, path };
  const lines = target.line === undefined ? "" : target.endLine ? t("files.lines", { line: target.line, end: target.endLine }) : t("files.line", { line: target.line });
  const why = missing ? t("files.notFound") : outside ? t(outsideText(home)) : "";
  const open = () => {
    if (missing || outside) return;
    if (folder) return home.shared ? undefined : openSessionFolder(home, path);
    openSessionFile(stRef.current, home, file, { line: target.line, endLine: target.endLine, gallery: replyImages?.gallery });
  };
  return (
    <span
      className={`fref ${code !== undefined ? "mono" : ""} ${missing || outside ? "gone" : ""}`}
      role="button"
      tabIndex={0}
      data-testid="file-tag"
      data-path={path}
      title={[why, path, lines].filter(Boolean).join(" · ")}
      onClick={(e) => {
        // Not when the click ends a selection that takes the tag in.
        const sel = window.getSelection();
        if (sel && !sel.isCollapsed && sel.containsNode(e.currentTarget, true)) return;
        open();
      }}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") (e.preventDefault(), open());
      }}
      onContextMenu={(e) => {
        e.preventDefault();
        e.stopPropagation();
        const only = missing ? "missing" : outside ? "outside" : folder ? "folder" : undefined;
        const opens = !missing && !outside && !(folder && home.shared);
        void fileMenu(stRef.current, home, { ...file, path: info?.path || target.path }, info?.folder ?? "", { open: opens ? open : undefined, line: target.line, only });
      }}
    >
      <FileIcon name={path} dir={folder} />
      <span className="fref-n">{code !== undefined ? target.path : children}</span>
      {target.line !== undefined && <span className="fref-l">{`:${target.line}${target.endLine ? `-${target.endLine}` : ""}`}</span>}
    </span>
  );
}
