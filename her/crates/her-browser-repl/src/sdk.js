(function () {
  "use strict";

  const DEFAULT_ACTION_TIMEOUT = 5000;
  const POLL_INTERVAL_MS = 100;

  class HostCallError extends Error {
    constructor(errObj) {
      super(errObj && errObj.message ? errObj.message : String(errObj));
      this.name = "HostCallError";
      this.hostError = errObj || null;
      this.fatal =
        errObj &&
        errObj.kind &&
        (errObj.kind.kind === "approval_required" ||
          errObj.kind.kind === "permission_denied" ||
          errObj.kind.kind === "sensitive_blocked");
    }
  }

  async function hostCall(method, params) {
    const raw = await __her_call(method, JSON.stringify(params || {}));
    const parsed = JSON.parse(raw);
    if (parsed.error) {
      throw new HostCallError(parsed.error);
    }
    return parsed.result;
  }

  function formatOutput(val) {
    if (typeof val === "string") return val;
    try {
      return JSON.stringify(val, null, 2);
    } catch (_) {
      return String(val);
    }
  }

  const output = {
    write(val) {
      __her_write(formatOutput(val));
    },
    image(img) {
      if (!img || typeof img.base64 !== "string") {
        throw new Error("output.image() expects a result from page.screenshot()");
      }
      __her_image(img.base64, img.mime || "image/png");
    },
  };

  async function sleep(ms) {
    const clamped = Math.max(0, Math.min(Number(ms) || 0, 60000));
    await hostCall("sleep", { ms: clamped });
  }

  class Locator {
    constructor(tabId, frameRef, steps) {
      this._tabId = tabId || null;
      this._frameRef = frameRef || null;
      this._steps = steps;
    }

    _clone(step) {
      return new Locator(this._tabId, this._frameRef, this._steps.concat([step]));
    }

    locator(selector) {
      return this._clone({ kind: "css", selector: String(selector) });
    }

    getByRole(role, opts) {
      const o = opts || {};
      return this._clone({
        kind: "ax",
        role: String(role),
        name: o.name !== undefined ? String(o.name) : null,
        exact: Boolean(o.exact),
      });
    }

    getByLabel(text, opts) {
      const o = opts || {};
      return this._clone({
        kind: "ax",
        name: String(text),
        exact: Boolean(o.exact),
      });
    }

    getByText(text, opts) {
      const o = opts || {};
      return this._clone({
        kind: "ax",
        text: String(text),
        exact: Boolean(o.exact),
      });
    }

    filter(opts) {
      const o = opts || {};
      return this._clone({
        kind: "filter",
        hasText: o.hasText !== undefined ? String(o.hasText) : null,
        role: o.role !== undefined ? String(o.role) : null,
        name: o.name !== undefined ? String(o.name) : null,
        exact: Boolean(o.exact),
      });
    }

    first() {
      return this._clone({ kind: "nth", index: 0 });
    }

    last() {
      return this._clone({ kind: "last" });
    }

    nth(index) {
      return this._clone({ kind: "nth", index: Number(index) });
    }

    async _resolveAll() {
      let current = null;
      for (const step of this._steps) {
        if (step.kind === "css") {
          if (current === null) {
            current = await hostCall("query_css", {
              tab: this._tabId,
              frame: this._frameRef,
              selector: step.selector,
            });
          } else {
            const next = [];
            for (const el of current) {
              const children = await hostCall("query_css", {
                tab: this._tabId,
                frame: this._frameRef,
                root_ref: el.ref,
                selector: step.selector,
              });
              for (const c of children) next.push(c);
            }
            current = next;
          }
        } else if (step.kind === "ax") {
          if (current === null) {
            current = await hostCall("query_ax", {
              tab: this._tabId,
              frame: this._frameRef,
              role: step.role || null,
              name: step.name || null,
              text: step.text || null,
              exact: Boolean(step.exact),
            });
          } else {
            const next = [];
            for (const el of current) {
              const children = await hostCall("query_ax", {
                tab: this._tabId,
                frame: this._frameRef,
                root_ref: el.ref,
                role: step.role || null,
                name: step.name || null,
                text: step.text || null,
                exact: Boolean(step.exact),
              });
              for (const c of children) next.push(c);
            }
            current = next;
          }
        } else if (step.kind === "filter") {
          if (current === null) current = [];
          current = current.filter((el) => {
            if (step.role && String(el.role || "").toLowerCase() !== step.role.toLowerCase()) {
              return false;
            }
            if (step.name !== null) {
              const nm = String(el.name || "");
              const ok = step.exact
                ? nm === step.name
                : nm.toLowerCase().includes(step.name.toLowerCase());
              if (!ok) return false;
            }
            if (step.hasText !== null) {
              const hay = String(el.text || el.name || "");
              const ok = step.exact
                ? hay === step.hasText
                : hay.toLowerCase().includes(step.hasText.toLowerCase());
              if (!ok) return false;
            }
            return true;
          });
        } else if (step.kind === "nth") {
          if (current === null) current = [];
          const idx = step.index < 0 ? current.length + step.index : step.index;
          current = idx >= 0 && idx < current.length ? [current[idx]] : [];
        } else if (step.kind === "last") {
          if (current === null) current = [];
          current = current.length > 0 ? [current[current.length - 1]] : [];
        }
      }
      return current || [];
    }

    async _resolveSingle(timeoutMs, requireVisible = false) {
      const timeout = timeoutMs !== undefined ? Number(timeoutMs) : DEFAULT_ACTION_TIMEOUT;
      const deadline = Date.now() + Math.max(0, timeout);
      while (true) {
        const matches = await this._resolveAll();
        if (matches.length === 1 && (!requireVisible || matches[0].visible !== false)) {
          return matches[0];
        }
        if (matches.length > 1) {
          const preview = matches
            .slice(0, 5)
            .map((m, i) => `  ${i}: ${m.label || m.role} [ref=${m.ref}]`)
            .join("\n");
          throw new Error(
            `Strict mode violation: locator matched ${matches.length} elements. Narrow it down or use .first() / .nth(i):\n${preview}`
          );
        }
        if (Date.now() >= deadline) {
          if (matches.length) throw new Error(`Locator timed out after ${timeout}ms: element is still hidden.`);
          throw new Error(`Locator timed out after ${timeout}ms: no matching element found.`);
        }
        await sleep(POLL_INTERVAL_MS);
      }
    }

    async waitFor(opts) {
      const o = opts || {};
      const state = o.state || "visible";
      const timeout = o.timeout !== undefined ? Number(o.timeout) : DEFAULT_ACTION_TIMEOUT;
      const deadline = Date.now() + Math.max(0, timeout);
      while (true) {
        const matches = await this._resolveAll();
        const visible = matches.some(m => m.visible !== false);
        if (state === "hidden" && !visible || state === "visible" && visible ||
            state === "detached" && !matches.length || state === "attached" && matches.length) return;
        if (Date.now() >= deadline) {
          throw new Error(`Locator waitFor(${state}) timed out after ${timeout}ms.`);
        }
        await sleep(POLL_INTERVAL_MS);
      }
    }

    async count() {
      const matches = await this._resolveAll();
      return matches.length;
    }

    async isVisible() {
      const matches = await this._resolveAll();
      return matches.some(m => m.visible !== false);
    }

    async allTextContents() {
      const matches = await this._resolveAll();
      return matches.map((m) => String(m.text !== undefined ? m.text : m.name || ""));
    }

    async textContent(opts) {
      const el = await this._resolveSingle(opts && opts.timeout);
      return await hostCall("element_text", { ref: el.ref });
    }

    async ref(opts) {
      const el = await this._resolveSingle(opts && opts.timeout);
      return el.ref;
    }

    async _act(action, extra, opts) {
      const o = opts || {};
      const el = await this._resolveSingle(o.timeout, action !== "upload");
      const params = Object.assign(
        {
          tab: this._tabId,
          ref: el.ref,
          action,
          settle: o.settle || "full",
          observe: Boolean(o.observe),
        },
        extra || {}
      );
      return await hostCall("act", params);
    }

    async click(opts) {
      return await this._act("click", null, opts);
    }
    async dblclick(opts) {
      return await this._act("double_click", null, opts);
    }
    async hover(opts) {
      return await this._act("hover", null, opts);
    }
    async fill(value, opts) {
      return await this._act("fill", { text: String(value) }, opts);
    }
    async type(text, opts) {
      return await this._act("type", { text: String(text) }, opts);
    }
    async press(key, opts) {
      return await this._act("press", { keys: String(key) }, opts);
    }
    async check(opts) {
      return await this._act("check", null, opts);
    }
    async uncheck(opts) {
      return await this._act("uncheck", null, opts);
    }
    async selectOption(values, opts) {
      const list = Array.isArray(values) ? values.map(String) : [String(values)];
      return await this._act("select", { values: list }, opts);
    }
    async scroll(delta, opts) {
      const d = delta || {};
      return await this._act("scroll", { dx: Number(d.dx || 0), dy: Number(d.dy || 0) }, opts);
    }
    async upload(paths, opts) {
      const list = Array.isArray(paths) ? paths.map(String) : [String(paths)];
      return await this._act("upload", { paths: list }, opts);
    }
  }

  class Page {
    #snapshot;
    #visual;

    constructor(tabId, frameRef) {
      this.id = tabId || null;
      this._frameRef = frameRef || null;
    }

    frame(ref) {
      return new Page(this.id, String(ref));
    }

    locator(selector) {
      return new Locator(this.id, this._frameRef, [{ kind: "css", selector: String(selector) }]);
    }

    getByRole(role, opts) {
      const o = opts || {};
      return new Locator(this.id, this._frameRef, [
        {
          kind: "ax",
          role: String(role),
          name: o.name !== undefined ? String(o.name) : null,
          exact: Boolean(o.exact),
        },
      ]);
    }

    getByLabel(text, opts) {
      const o = opts || {};
      return new Locator(this.id, this._frameRef, [
        { kind: "ax", name: String(text), exact: Boolean(o.exact) },
      ]);
    }

    getByText(text, opts) {
      const o = opts || {};
      return new Locator(this.id, this._frameRef, [
        { kind: "ax", text: String(text), exact: Boolean(o.exact) },
      ]);
    }

    async goto(url, opts) {
      const o = opts || {};
      const res = await hostCall("navigate", {
        tab: this.id,
        url: String(url),
        browser: o.browser || null,
      });
      if (res && res.tab) this.id = res.tab;
      return res;
    }

    async snapshot(opts) {
      const o = opts || {};
      const params = {
        tab: this.id,
        mode: o.mode || "tree",
        query: o.query || null,
        root: o.root || null,
        frame: o.frame || this._frameRef || null,
      };
      const result = await hostCall("snapshot", params);
      if (!o.delta) return result;
      const key = JSON.stringify([result.tab, result.url, params]);
      const prev = this.#snapshot;
      const revision = (prev?.revision || 0) + 1;
      const lines = result.text.split("\n");
      this.#snapshot = { key, revision, lines };
      const full = () => ({ ...result, kind: "full", revision });
      if (o.full || !prev || prev.key !== key) return full();
      const before = prev.lines;
      let start = 0, end = 0;
      while (start < lines.length && lines[start] === before[start]) start++;
      const base = { tab: result.tab, revision, baseRevision: prev.revision };
      if (start === lines.length && start === before.length) return { ...base, kind: "unchanged" };
      while (end < Math.min(before.length, lines.length) - start &&
             lines[lines.length-1-end] === before[before.length-1-end]) end++;
      const patch = { startLine: start, deleteCount: before.length - start - end, lines: lines.slice(start, lines.length - end) };
      if (JSON.stringify(patch).length >= result.text.length) return full();
      return { ...base, kind: "delta", ...patch };
    }

    async visualDiff() {
      const sample = await hostCall("screenshot", { tab: this.id, visual_sample: true });
      const prev = this.#visual;
      this.#visual = sample;
      const { tab, url, width, height, pixels } = sample;
      if (!prev || tab !== prev.tab || url !== prev.url || width !== prev.width || height !== prev.height) {
        return { tab, kind: "baseline" };
      }
      let changed = 0;
      for (let i = 0; i < pixels.length; i += 3) {
        if (Math.abs(pixels[i]-prev.pixels[i]) > 16 || Math.abs(pixels[i+1]-prev.pixels[i+1]) > 16 ||
            Math.abs(pixels[i+2]-prev.pixels[i+2]) > 16) changed++;
      }
      return { tab, kind: changed ? "changed" : "unchanged", fraction: changed / (width * height) };
    }

    async screenshot(opts) {
      const o = opts || {};
      return await hostCall("screenshot", {
        tab: this.id,
        full_page: Boolean(o.fullPage),
      });
    }

    async wait(opts) {
      const o = opts || {};
      if (o.ms !== undefined && !o.text && !o.gone && !o.networkIdle) {
        await sleep(o.ms);
        return { ok: true };
      }
      return await hostCall("wait", {
        tab: this.id,
        text: o.text || null,
        gone: o.gone || null,
        network_idle: Boolean(o.networkIdle),
        seconds: o.seconds !== undefined ? Number(o.seconds) : o.ms !== undefined ? Number(o.ms) / 1000 : null,
      });
    }

    async console(opts) {
      const o = opts || {};
      return await hostCall("console", {
        tab: this.id,
        clear: Boolean(o.clear),
      });
    }

    async eval(expression) {
      return await hostCall("eval", {
        tab: this.id,
        expression: String(expression),
      });
    }

    async click(ref, opts) {
      const o = opts || {};
      return await hostCall("act", {
        tab: this.id,
        ref: String(ref),
        action: "click",
        settle: o.settle || "full",
        observe: Boolean(o.observe),
      });
    }

    async fill(ref, value, opts) {
      const o = opts || {};
      return await hostCall("act", {
        tab: this.id,
        ref: String(ref),
        action: "fill",
        text: String(value),
        settle: o.settle || "full",
        observe: Boolean(o.observe),
      });
    }

    async act(action, opts) {
      const o = opts || {};
      return await hostCall("act", Object.assign({ tab: this.id, action: String(action), settle: o.settle || "full" }, o));
    }
  }

  const tabs = {
    async list() {
      return await hostCall("tabs_list", {});
    },
    async open(url, opts) {
      const o = opts || {};
      const res = await hostCall("tabs_open", {
        url: String(url),
        browser: o.browser || null,
      });
      return new Page(res && res.tab ? res.tab : null);
    },
    async select(tabId) {
      const res = await hostCall("tabs_select", { tab: String(tabId) });
      return new Page(res && res.tab ? res.tab : String(tabId));
    },
    async close(tabId) {
      return await hostCall("tabs_close", { tab: String(tabId) });
    },
    current() {
      return new Page(null);
    },
  };

  globalThis.state = {};
  globalThis.output = output;
  globalThis.tabs = tabs;
  globalThis.page = tabs.current();
  globalThis.sleep = sleep;
  globalThis.console = {
    log(...args) {
      output.write(args.map(formatOutput).join(" "));
    },
    info(...args) {
      output.write(args.map(formatOutput).join(" "));
    },
    warn(...args) {
      output.write("[warn] " + args.map(formatOutput).join(" "));
    },
    error(...args) {
      output.write("[error] " + args.map(formatOutput).join(" "));
    },
  };
})();
