import { Code, ConnectError } from "@connectrpc/connect";
import { OfficeChatContext } from "../../src/renderer/src/OfficeChat";
import { createRoot } from "react-dom/client";
import { OfficeView } from "../../src/renderer/src/OfficeView";

const name = location.search.slice(1);
document.documentElement.lang = navigator.language;
window.fontRequests = [];
window.saves = [];
window.hermesh = {
  pathForFile: file => file.name,
  closeOfficeCopy: id => { window.closedCopy = id; },
  officeFont: async family => { window.fontRequests.push(family); return null; },
  saveOfficeCopy: async (file, data, id, saveAs) => {
    window.saves.push({ id, saveAs });
    if (window.cancelSave) return null;
    window.saved = data;
    return "copy-" + file;
  },
};
const rpc = {
  async request(method, params) {
    if (!navigator.onLine) throw new Error("Unexpected RPC while offline");
    const result = await window.requestWorkbook(method, params);
    if (method === "xlsx/merge" && window.loseReply) {
      window.loseReply = false;
      throw Object.assign(new Error("Reply lost"), { kind: "disconnected" });
    }
    return result;
  },
};
const host = window.requestWorkbook ? { session: "test", path: name, rpc } : undefined;
const root = createRoot(document.getElementById("root"));
const sync = window.syncOffice ? async (revision, data) => {
  const result = await window.syncOffice(revision, data && Array.from(data));
  if (result.conflict) throw new ConnectError("Stale file", Code.Aborted);
  return { revision: result.revision, data: Uint8Array.from(result.data) };
} : undefined;
{
  const bytes = new Uint8Array(await (await fetch("/" + name)).arrayBuffer());
  const chat = {
    session: "test", selection: { current: null }, reveal: { current: null }, available: true, edits: [],
    op: async op => { window.promptSent = op; return true; },
    quote: text => { window.quoted = text; },
  };
  window.renderChat = edits => root.render(<OfficeChatContext.Provider value={{ ...chat, edits }}>
    <OfficeView scope={name} name={name} bytes={bytes} host={host} sync={sync} />
  </OfficeChatContext.Provider>);
  window.renderChat([]);
}
