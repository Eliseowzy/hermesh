import type { MenuItem } from "../../../../shared/bridge";
import { i18n } from "../../../../shared/i18n";
import type { Store } from "../../store";
import type { FilesHome, SessionFile } from "./files";

const t = i18n.getFixedT(null, "session");

/** A file's menu items for where it is, when its session works on this computer: the system's file browser, a terminal. */
export const placeItems = (home: FilesHome): MenuItem[] =>
  home.local
    ? [
        { id: "reveal", label: t("files.revealFinder") },
        { id: "terminal", label: t("inspector.openInTerminal") },
      ]
    : [];

/** Does what `placeItems` offered; any other id is not its own. */
export function openPlace(st: Store, id: string | null | undefined, file: SessionFile) {
  if (id !== "reveal" && id !== "terminal") return;
  const done = id === "reveal" ? window.hermesh?.revealSessionFile(file) : window.hermesh?.openSessionFileInTerminal(file);
  void done?.then(
    (ok) => ok || st.show(t("files.notFound")),
    (e: unknown) => st.show(t("files.failed", { message: e instanceof Error ? e.message : String(e) })),
  );
}
