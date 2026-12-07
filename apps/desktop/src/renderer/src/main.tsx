import "./i18n";
import { I18nextProvider } from "react-i18next";
import { createRoot } from "react-dom/client";
import { i18n } from "../../shared/i18n";
import { App } from "./App";
import { initAppearance } from "./appearance";
import { releaseWhileHidden } from "./memory";
import { RootBoundary } from "./RootBoundary";
import { platform } from "./platform";
import { initRunningMotion } from "./runningMotion";
import { initWindowVisibility } from "./visibility";
import "./styles.css";

document.documentElement.dataset.platform = platform;

initAppearance();
initRunningMotion();

// Titles go grey while another window has the focus (the .blurred rules).
window.hermesh?.onWindowFocus((focused) => document.documentElement.classList.toggle("blurred", !focused));

// Pause infinite animations while the window is hidden or minimized so the compositor and GPU go completely idle.
initWindowVisibility();

// A scroller shows its scrollbar while it moves and for a moment after, as macOS overlays do (app.css).
const settle = new WeakMap<Element, number>();
document.addEventListener("scroll", (e) => {
  const el = e.target instanceof Element ? e.target : document.documentElement;
  el.classList.add("scrolling");
  clearTimeout(settle.get(el));
  settle.set(el, window.setTimeout(() => el.classList.remove("scrolling"), 1000));
}, { capture: true, passive: true });

// Memory a long conversation held goes back while the window is hidden (memory.ts).
releaseWhileHidden();

createRoot(document.getElementById("root")!).render(
  <I18nextProvider i18n={i18n}>
    <RootBoundary>
      <App />
    </RootBoundary>
  </I18nextProvider>,
);
