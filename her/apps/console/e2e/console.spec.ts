import { expect, test, type Page } from "@playwright/test";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { startStandIn, type StandIn } from "../scripts/stand-in.ts";
import { zip } from "./zip.ts";

// The console as the owner uses it, in a headless browser, against hermeshd's routes (the
// stand-in) and a real her: a model from an API key, a connector by address with its tools, a
// skill uploaded and turned off, a web search key, a site allowed. What the page says is checked,
// and what her wrote in its files.

let site: StandIn;
test.beforeAll(async () => {
  site = await startStandIn();
});
test.afterAll(async () => {
  await site?.close();
});

const read = (file: string) => {
  try {
    return readFileSync(path.join(site.home, file), "utf8");
  } catch {
    return "";
  }
};
const nav = (page: Page, name: string) => page.getByRole("navigation", { name: "Pages" }).getByRole("button", { name, exact: true }).click();

test("custom HTTP and stdio connectors", async ({ page }) => {
  await page.goto(site.url);
  await test.step("a connector added by address, checked, its tools listed", async () => {
    await nav(page, "Connectors");
    await page.getByRole("button", { name: "Add Connector" }).click();
    const sheet = page.getByRole("dialog", { name: "Add Connector" });
    await sheet.getByLabel("Name").fill("sim");
    await sheet.getByLabel("Address").fill(site.mcpUrl);
    await sheet.getByRole("button", { name: "Connect" }).click();
    await expect(sheet.getByText("Checked: the server accepted the connection; no authentication needed.")).toBeVisible();
    await sheet.getByRole("button", { name: "Add", exact: true }).click();
    await expect(sheet.getByText("Added sim")).toBeVisible();
    await expect(sheet.getByText("17 tools · available in new conversations")).toBeVisible();
    await sheet.getByRole("button", { name: "Done" }).click();
    const row = page.locator(".cz-row", { hasText: "sim" });
    await expect(row).toContainText("Ready · 17 tools");
    await row.click();
    await expect(page.locator(".cz-tool", { hasText: "repo_patch" })).toBeVisible();
    await expect(page.locator(".cz-tool")).toHaveCount(17);
    expect(read("config.toml")).toContain("[mcp_servers.sim]");
    expect(read("config.toml")).toContain(`url = "${site.mcpUrl}"`);
    await page.getByRole("button", { name: "Back to Connectors" }).click();
    await expect(row).toBeVisible();
  });

  await test.step("manual local stdio connector: simple default fields, collapsible advanced, error prompts, and signed approval", async () => {
    const name = "hello-" + "a".repeat(26);
    await page.getByRole("button", { name: "Add Connector" }).click();
    const sheet = page.getByRole("dialog", { name: "Add Connector" });
    // Explicit transport switcher: Remote URL (HTTP) vs Local Program (stdio).
    await sheet.getByRole("button", { name: "Local Program (stdio)" }).click();
    const local = page.getByRole("dialog", { name: "Add Local Program (stdio)" });
    // Shows execution device callout clearly; JSON box and Advanced fields are NOT cluttering the default view.
    await expect(local).toContainText("Runs on");
    await expect(local).toContainText("(stdio, no shell)");
    await expect(local.getByLabel("MCP JSON")).toHaveCount(0);
    await expect(local.getByRole("button", { name: /Advanced/ })).toHaveAttribute("aria-expanded", "false");
    await expect(local.getByRole("button", { name: "Import JSON…" })).toBeVisible();

    // Error prompts: reject shell syntax in Executable and credential references in Arguments.
    await local.getByLabel("Executable").fill("node server.js && whoami");
    await local.getByRole("button", { name: "Add and Approve" }).click();
    await expect(local).toContainText("Shell operators");
    await local.getByLabel("Executable").fill(process.execPath);
    await local.getByLabel("Argument 1").fill("--token=${credential:mcp.hello.TOKEN}");
    await local.getByRole("button", { name: "Add and Approve" }).click();
    await expect(local).toContainText("Do not put ${credential:...} in arguments");

    // Fill structured Executable, Argument 1, and expand Advanced for Name & Environment variables (including a locked secret).
    await local.getByLabel("Argument 1").fill(path.join(import.meta.dirname, "mcp-stdio.mjs"));
    await local.getByRole("button", { name: /Advanced/ }).click();
    await expect(local.getByRole("button", { name: /Advanced/ })).toHaveAttribute("aria-expanded", "true");
    await local.getByLabel("Name", { exact: true }).fill(name);
    await local.getByRole("button", { name: "Add a row" }).click();
    await local.getByLabel("Name", { exact: true }).nth(1).fill("GREETING");
    await local.getByLabel("Value").fill("hi");
    await local.getByRole("button", { name: "Add a row" }).click();
    await local.getByLabel("Name", { exact: true }).nth(2).fill("API_TOKEN");
    await local.getByLabel("Value").nth(1).fill("secret-e2e-token-12345");
    await local.getByRole("button", { name: "Add and Approve" }).click();
    await expect(local.getByText(`Added ${name}`, { exact: true })).toBeVisible();
    await expect(local.getByText("say_hello")).toBeVisible();
    await local.getByRole("button", { name: "Done" }).click();
    const row = page.locator(".cz-row", { hasText: name });
    await expect(row).toContainText("Ready · 1 tool");
    expect(read("config.toml")).toContain(`[mcp_servers.${name}]`);
    expect(read("config.toml")).toContain(`command = ${JSON.stringify(process.execPath)}`);
    expect(read("config.toml")).toContain('GREETING = "hi"');
    // Secret value is never written in plaintext to config.toml; only its credential reference is stored.
    const original = read("config.toml").match(/API_TOKEN = "(\$\{credential:mcp-stdio\.[A-Za-z0-9_-]{32}\.[a-f0-9]{20}\})"/)?.[1];
    expect(original).toBeDefined();
    expect(read("config.toml")).not.toContain("secret-e2e-token-12345");

    // Add extra existing TOML fields to verify editing does not drop unrelated fields.
    const cfgPath = path.join(site.home, "config.toml");
    writeFileSync(
      cfgPath,
      read("config.toml").replace(`[mcp_servers.${name}]\n`, `[mcp_servers.${name}]\ndescription = "Keep existing description"\nstartup_timeout_secs = 45\n`),
    );

    // Detail page shows execution host and allows structured editing without losing existing fields.
    await row.click();
    await expect(page.getByText("Execution host")).toBeVisible();
    await page.getByRole("button", { name: "More" }).click();
    await page.getByRole("menuitem", { name: "Edit Configuration…" }).click();
    const edit = page.getByRole("dialog", { name: `Edit ${name}` });
    await expect(edit).toContainText("Runs on");
    await expect(edit.getByLabel("Executable")).toHaveValue(process.execPath);
    await expect(edit.getByLabel("Argument 1")).toHaveValue(path.join(import.meta.dirname, "mcp-stdio.mjs"));
    // Existing env vars auto-expand Advanced on edit so nothing is hidden or lost.
    await expect(edit.getByRole("button", { name: /Advanced/ })).toHaveAttribute("aria-expanded", "true");
    const token = edit.getByLabel("Value").and(edit.locator('input[type="password"]'));
    await expect(token).toHaveAttribute("type", "password");
    await expect(token).toHaveValue("");
    await token.fill("rotated-e2e-token");
    await page.route("**/command-connector", (route) => route.fulfill({ status: 403, body: "The owner declined to sign" }), { times: 1 });
    await edit.getByRole("button", { name: "Save and Approve" }).click();
    await expect(edit.getByText("The owner declined to sign")).toBeVisible();
    expect(read("config.toml")).toContain(original!);
    expect(read("credentials.toml")).toContain("secret-e2e-token-12345");
    expect(read("credentials.toml")).not.toContain("rotated-e2e-token");
    await edit.getByRole("button", { name: "Save and Approve" }).click();
    await expect(edit).toBeHidden();
    expect(read("config.toml")).not.toContain(original!);
    expect(read("config.toml")).not.toContain("rotated-e2e-token");
    expect(read("config.toml")).toContain('GREETING = "hi"');
    expect(read("config.toml")).toContain('description = "Keep existing description"');
    expect(read("config.toml")).toContain("startup_timeout_secs = 45");
    expect(read("credentials.toml")).toContain("rotated-e2e-token");
    expect(read("credentials.toml")).not.toContain("secret-e2e-token-12345");
    await page.getByRole("button", { name: "Back to Connectors" }).click();
  });

  await test.step("independent JSON import pre-fills the same form without auto-starting or writing before approval", async () => {
    let commandCalls = 0;
    const countCommand = () => {
      commandCalls++;
    };
    const onReq = (req: { url: () => string; method: () => string }) => {
      if (req.method() === "POST" && req.url().includes("/command-connector")) countCommand();
    };
    page.on("request", onReq);
    try {
      await page.getByRole("button", { name: "Add Connector" }).click();
      const sheet = page.getByRole("dialog", { name: "Add Connector" });
      await sheet.getByRole("button", { name: "Local Program (stdio)" }).click();
      const local = page.getByRole("dialog", { name: "Add Local Program (stdio)" });
      await local.getByRole("button", { name: "Import JSON…" }).click();
      const importer = page.getByRole("dialog", { name: "Import MCP JSON" });
      // Manual fields are not shown simultaneously with JSON import.
      await expect(importer.getByLabel("Executable")).toHaveCount(0);
      await expect(importer).toContainText("Runs on");

      // Invalid JSON & bad structure errors.
      await importer.getByLabel("MCP JSON").fill("{not valid");
      await importer.getByRole("button", { name: "Parse & Fill Form" }).click();
      await expect(importer).toContainText("not valid JSON");
      await importer.getByLabel("MCP JSON").fill(JSON.stringify({ command: process.execPath, args: "not-an-array" }));
      await importer.getByRole("button", { name: "Parse & Fill Form" }).click();
      await expect(importer).toContainText("args must be an array of strings");

      // Valid harmless fixture JSON with secret-looking env var & unsupported field (cwd).
      await importer.getByLabel("MCP JSON").fill(
        JSON.stringify({
          mcpServers: {
            "imported-stdio": {
              command: process.execPath,
              args: [path.join(import.meta.dirname, "mcp-stdio.mjs"), "from-json"],
              env: { IMPORT_TOKEN: "import-secret-999", MODE: "safe" },
              cwd: "/tmp",
            },
          },
        }),
      );
      await importer.getByRole("button", { name: "Parse & Fill Form" }).click();

      // Pre-fills the same manual form for review, auto-expands Advanced because env was imported, and NEVER auto-starts.
      await expect(local.getByText(/Pre-filled from JSON.*cwd/)).toBeVisible();
      await expect(local.getByLabel("Executable")).toHaveValue(process.execPath);
      await expect(local.getByLabel("Argument 1")).toHaveValue(path.join(import.meta.dirname, "mcp-stdio.mjs"));
      await expect(local.getByLabel("Argument 2")).toHaveValue("from-json");
      await expect(local.getByRole("button", { name: /Advanced/ })).toHaveAttribute("aria-expanded", "true");
      await expect(local.getByLabel("Name", { exact: true }).first()).toHaveValue("imported-stdio");
      const secretInput = local.getByLabel("Value").and(local.locator('input[type="password"]'));
      await expect(secretInput).toHaveValue("import-secret-999");

      // Verify import did NOT call command-connector, did NOT write config.toml, and did NOT write credentials.toml.
      expect(commandCalls).toBe(0);
      expect(read("config.toml")).not.toContain("[mcp_servers.imported-stdio]");
      expect(read("credentials.toml")).not.toContain("import-secret-999");

      // Now explicitly approve to save and start.
      await local.getByRole("button", { name: "Add and Approve" }).click();
      await expect(local.getByText("Added imported-stdio", { exact: true })).toBeVisible();
      await expect(local.getByText("say_hello")).toBeVisible();
      await local.getByRole("button", { name: "Done" }).click();
      expect(commandCalls).toBe(1);
      await expect(page.locator(".cz-row", { hasText: "imported-stdio" })).toContainText("Ready · 1 tool");
      expect(read("config.toml")).toContain("[mcp_servers.imported-stdio]");
      expect(read("config.toml")).toContain('MODE = "safe"');
      expect(read("config.toml")).not.toContain("import-secret-999");
      expect(read("credentials.toml")).toContain("import-secret-999");
    } finally {
      page.off("request", onReq);
    }
  });

});

test.describe("iPhone console layout", () => {
  test.use({ viewport: { width: 393, height: 852 }, hasTouch: true });
  test("custom HTTP and stdio connectors on an iPhone-sized screen", async ({ page }) => {
    await page.goto(site.url + "#connectors");
    await page.getByRole("button", { name: "Add Connector" }).tap();
    const remote = page.getByRole("dialog", { name: "Add Connector" });
    await expect(remote.getByRole("button", { name: "Remote URL (HTTP)" })).toHaveAttribute("aria-pressed", "true");
    await remote.getByLabel("Name", { exact: true }).fill("mobile-http");
    await remote.getByLabel("Address").fill(site.mcpUrl + "?mobile=1");
    await remote.getByRole("button", { name: "Connect" }).tap();
    await expect(remote.getByText("Checked: the server accepted the connection; no authentication needed.")).toBeVisible();
    await remote.getByRole("button", { name: "Add", exact: true }).tap();
    await remote.getByRole("button", { name: "Done" }).tap();
    await expect(page.locator(".cz-row", { hasText: "mobile-http" })).toContainText("Ready · 17 tools");
    await page.getByRole("button", { name: "Add Connector" }).tap();
    await remote.getByRole("button", { name: "Local Program (stdio)" }).tap();
    const local = page.getByRole("dialog", { name: "Add Local Program (stdio)" });
    await expect(local).toContainText("(stdio, no shell)");
    await expect(local.getByLabel("MCP JSON")).toHaveCount(0);
    await local.getByRole("button", { name: "Import JSON…" }).tap();
    const importer = page.getByRole("dialog", { name: "Import MCP JSON" });
    await importer.getByLabel("MCP JSON").fill(
      JSON.stringify({
        mcpServers: {
          "Phone_stdio-1": {
            command: process.execPath,
            args: [path.join(import.meta.dirname, "mcp-stdio.mjs"), "mobile"],
          },
        },
      }),
    );
    await importer.getByRole("button", { name: "Parse & Fill Form" }).tap();
    await expect(local.getByLabel("Executable")).toHaveValue(process.execPath);
    await expect(local.getByLabel("Argument 1")).toHaveValue(path.join(import.meta.dirname, "mcp-stdio.mjs"));
    await local.getByRole("button", { name: "Add and Approve" }).tap();
    await expect(local.getByText("say_hello")).toBeVisible();
    await local.getByRole("button", { name: "Done" }).tap();
    await expect(page.locator(".cz-row", { hasText: "Phone_stdio-1" })).toContainText("Ready · 1 tool");
  });
});

test("an environment set up from its console", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto(site.url);

  // The mock's service is in models.toml without a key: a service of the person's own, listed as
  // one; its key is set from its models, and her asks the service again with it.
  await test.step("an API key connects a model service, on the page the console opens on", async () => {
    await expect(page.getByRole("navigation", { name: "Pages" }).getByRole("button", { name: "Models", exact: true })).toHaveAttribute("aria-current", "page");
    const row = page.locator(".mrow", { hasText: "Mock" });
    await row.getByRole("button", { name: "Manage Models" }).click();
    const manage = page.getByRole("dialog", { name: /Mock/ });
    await manage.getByRole("button", { name: "Set Key…" }).click();
    const sheet = page.getByRole("dialog", { name: "Set Key" });
    await sheet.getByLabel("API Key").fill("sk-e2e");
    await sheet.getByRole("button", { name: "Save" }).click();
    await expect(sheet).toBeHidden();
    await expect(page.getByText("Key saved")).toBeVisible();
    await expect(row).toContainText(new URL(site.modelUrl).host);
  });

  await test.step("a skill uploaded as an archive, read, and turned off", async () => {
    const dir = mkdtempSync(path.join(tmpdir(), "her-console-e2e-"));
    const archive = path.join(dir, "weekly-notes.zip");
    writeFileSync(
      archive,
      zip({
        "weekly-notes/SKILL.md": "---\nname: weekly-notes\ndescription: Turns a week's notes into a short summary.\n---\n# Weekly notes\n\nRead `references/format.md`, then write the summary.\n",
        "weekly-notes/references/format.md": "# Format\n\nThree headings: done, next, blocked.\n",
      }),
    );
    await nav(page, "Skills");
    await page.getByRole("button", { name: "Upload Skill" }).click();
    const sheet = page.getByRole("dialog", { name: "Upload Skill" });
    await sheet.locator("input[type=file]").setInputFiles(archive);
    await expect(sheet.getByText("Found a skill. Check it:")).toBeVisible();
    rmSync(dir, { recursive: true, force: true });
    await expect(sheet.getByText("Turns a week's notes into a short summary.")).toBeVisible();
    await sheet.getByRole("button", { name: "Add", exact: true }).click();
    await expect(page.getByText("Added weekly-notes; new conversations can use it")).toBeVisible();
    const row = page.locator(".cz-row", { hasText: "weekly-notes" });
    await expect(row).toBeVisible();
    await row.click();
    await expect(page.getByRole("heading", { name: "Weekly notes" })).toBeVisible();
    await page.getByRole("navigation", { name: "Files" }).getByRole("button", { name: "format.md" }).click();
    await expect(page.getByRole("heading", { name: "Format" })).toBeVisible();
    await page.getByRole("switch", { name: "Turn Off weekly-notes" }).click();
    await expect(page.getByText("Turned off weekly-notes for new conversations")).toBeVisible();
    await expect(page.getByRole("switch", { name: "Turn On weekly-notes" })).toHaveAttribute("aria-checked", "false");
    await expect.poll(() => read("config.toml")).toMatch(/^disabled = \["[^"]*\/skills\/weekly-notes"\]$/m);
  });

  await test.step("a web search key, tried with a real search before it is kept", async () => {
    await nav(page, "Web Search");
    await page.getByRole("listitem", { name: "Tavily" }).getByRole("button", { name: "Add Key" }).click();
    const sheet = page.getByRole("dialog", { name: "Add Tavily Key" });
    await sheet.getByLabel("API Key").fill("tvly-e2e");
    await sheet.getByRole("button", { name: "Save and Test" }).click();
    await expect(page.getByText(/^Tavily works · 3 results/)).toBeVisible();
    await expect(page.getByRole("listitem", { name: "Tavily" })).toContainText("Key added · 1,000 free a month");
    expect(read("credentials.toml")).toContain("web-search.tavily");
  });

  await test.step("a site Her may open and act on without asking", async () => {
    await nav(page, "Browser");
    await page.getByLabel("Site to add", { exact: true }).fill("Example.com/docs");
    await page.getByRole("button", { name: "Add", exact: true }).click();
    await expect(page.getByText("example.com: Open and Act")).toBeVisible();
    await expect(page.getByLabel("Permission for example.com")).toHaveValue("act");
    await expect.poll(() => read("config.toml")).toContain('"https://example.com" = "act"');
  });

  await test.step("the guide to the owner's own Chrome goes by the system her runs on", async () => {
    // her runs on this computer: its folder for the extension, and its file window's shortcut.
    const linux = process.platform === "linux";
    await expect(page.locator(".yours")).toContainText(`on the ${linux ? "Linux computer" : "Mac"} Her runs on`);
    await page.getByRole("button", { name: "Connect", exact: true }).click();
    const guide = page.getByRole("dialog", { name: "Connect Your Chrome" });
    await expect(guide).toContainText(`Add the Hermesh extension to Chrome on the ${linux ? "Linux computer" : "Mac"} Her runs on.`);
    await expect(guide).toContainText(linux ? "press Ctrl+L" : "press ⇧⌘G");
    await expect(guide.locator("code").last()).toHaveText(linux ? "~/.local/share/hermesh/chrome-extension" : "~/Library/Application Support/Hermesh/Chrome Extension");
    // Its two places open on that computer at a click: the extensions page, in the default browser
    // (Google Chrome, as the stand-in's osascript says), and the extension's folder.
    await guide.getByRole("button", { name: "Open", exact: true }).click();
    await expect.poll(() => site.opened()).toContain(linux ? "google-chrome chrome://extensions" : "open -a /Applications/Google Chrome.app chrome://extensions");
    const reveal = guide.getByRole("button", { name: "Show Folder" });
    await reveal.click();
    // hermeshd puts the extension there when it starts; here nothing has yet.
    await expect(guide.locator(".set-note.warn")).toContainText("the Hermesh extension is not in");
    const folder = path.join(site.home, "user", linux ? ".local/share/hermesh/chrome-extension" : "Library/Application Support/Hermesh/Chrome Extension");
    mkdirSync(folder, { recursive: true });
    writeFileSync(path.join(folder, "manifest.json"), "{}");
    await reveal.click();
    await expect.poll(() => site.opened()).toContain(linux ? `xdg-open ${folder}` : `open -R ${folder}`);
    await expect(guide.locator(".set-note.warn")).toBeHidden();
    await guide.getByRole("button", { name: "Close" }).click();
    await expect(guide).toBeHidden();
    // Sent here to connect it (the Mac app's chat does so): the guide opens by itself, and the address goes back to the page.
    await page.goto(`${site.url}#browser/connect`);
    await expect(page.getByRole("dialog", { name: "Connect Your Chrome" })).toBeVisible();
    await expect.poll(() => new URL(page.url()).hash).toBe("#browser");
    await page.getByRole("dialog", { name: "Connect Your Chrome" }).getByRole("button", { name: "Close" }).click();
  });

  await test.step("browser control: a switch for all of it, and new pages in the built-in browser until the owner's Chrome connects", async () => {
    const toggle = page.getByRole("switch", { name: "Allow Her to Control Browsers" });
    // No desktop app shows browsers here, and the owner's Chrome is not used: off, and not set.
    await expect(toggle).toHaveAttribute("aria-checked", "false");
    const chosen = page.getByLabel("Default Browser");
    await expect(chosen).toBeDisabled();
    await expect(chosen).toHaveValue("builtin");
    await expect(page.locator(".browser-control")).toContainText("Connect your Chrome to choose it.");
    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-checked", "true");
    await expect.poll(() => read("config.toml")).toMatch(/^\[browser\][^[]*^enabled = true$/m);
    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-checked", "false");
    await expect.poll(() => read("config.toml")).toMatch(/^\[browser\][^[]*^enabled = false$/m);
    await expect(page.locator(".browser-rest")).toHaveClass(/\boff\b/);
    await toggle.click();
    await expect(page.locator(".browser-rest")).not.toHaveClass(/\boff\b/);
    await expect.poll(() => read("config.toml")).toMatch(/^\[browser\][^[]*^enabled = true$/m);
  });

  await test.step("all sites ask unless set; a site set apart asks whatever all sites allow", async () => {
    const all = page.getByLabel("Permission for All Sites");
    await expect(all).toHaveValue("ask");
    await all.selectOption("navigate");
    await expect.poll(() => read("config.toml")).toContain('"*" = "navigate"');
    await expect(page.locator(".site-row", { hasText: "All Sites" })).toContainText("acting on them asks first");
    await page.getByLabel("Site to add", { exact: true }).fill("bank.example");
    await page.getByLabel("Permission for the site to add").selectOption("ask");
    await page.getByRole("button", { name: "Add", exact: true }).click();
    await expect(page.getByLabel("Permission for bank.example")).toHaveValue("ask");
    await expect.poll(() => read("config.toml")).toContain('"https://bank.example" = "ask"');
    await all.selectOption("ask");
    await expect.poll(() => read("config.toml")).not.toContain('"*"');
  });

  await test.step("the built-in browser: the Chrome her found", async () => {
    const row = page.locator("section.builtin .frow");
    const chrome = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
    if (process.platform === "darwin" && existsSync(chrome)) {
      await expect(row.locator(".fn")).toHaveText("Google Chrome");
      await expect(row.locator(".fn")).toHaveAttribute("title", chrome);
      await expect(row.locator(".fdesc")).toHaveText(/^Her opens pages in her own Google Chrome on the Mac she runs on, without your sign-ins/);
    } else {
      await expect(row.locator(".fdesc")).toHaveText(/without your sign-ins|There is no Chrome on the/);
    }
    await expect(page.locator("section.builtin").getByRole("switch")).toHaveCount(0);
  });

  await test.step("a dropped connection is opened again, and the page goes on working", async () => {
    site.drop();
    await expect(page.locator(".conn-bar")).toHaveText("Connecting to Her…");
    await expect(page.locator(".conn-bar")).toBeHidden();
    await nav(page, "Browser");
    await page.getByLabel("Site to add", { exact: true }).fill("docs.example.org");
    await page.getByLabel("Permission for the site to add").selectOption("navigate");
    await page.getByRole("button", { name: "Add", exact: true }).click();
    await expect(page.getByLabel("Permission for docs.example.org")).toHaveValue("navigate");
    await expect.poll(() => read("config.toml")).toContain('"https://docs.example.org" = "navigate"');
  });

  expect(errors).toEqual([]);
});

// A service added by its address (her/docs/kernel/custom-endpoint-design.md §3.1), as the owner
// adds one: only its address; her probes her-mock's gateway, which speaks Chat Completions and
// Anthropic Messages and lists a Claude model, the mock's own and one nothing describes.
test("a custom service added by its address, described, checked again and removed", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const address = `${site.modelUrl}/gateway/v1`;
  const host = new URL(site.modelUrl).host;
  await page.goto(site.url);
  await nav(page, "Models");

  await test.step("an address nothing answers at is not saved, and the form says why", async () => {
    await page.getByRole("button", { name: "Add a Service" }).click();
    const sheet = page.getByRole("dialog", { name: "Add a Service" });
    await sheet.locator(".provider-choice", { hasText: "Custom Service" }).click();
    await sheet.getByLabel("Address").fill("http://127.0.0.1:9/v1");
    await sheet.getByRole("button", { name: "Connect" }).click();
    await expect(sheet.getByRole("alert")).toContainText("Cannot reach this address");
    await sheet.getByRole("button", { name: "Close" }).click();
    expect(read("models.toml")).not.toContain("127.0.0.1:9");
  });

  await test.step("the address alone is enough: her finds its protocols and models", async () => {
    await page.getByRole("button", { name: "Add a Service" }).click();
    const sheet = page.getByRole("dialog", { name: "Add a Service" });
    await sheet.locator(".provider-choice", { hasText: "Custom Service" }).click();
    await sheet.getByLabel("Address").fill(address);
    await sheet.getByLabel("Name").fill("Acme Gateway");
    await sheet.getByRole("button", { name: "Connect" }).click();
    const added = sheet.getByTestId("custom-added");
    await expect(added).toContainText("Acme Gateway");
    await expect(added).toContainText(/Found 3 models, \d with known details/);
    await expect(added).toContainText("Protocols: OpenAI Chat Completions, Anthropic Messages");
    await expect(added).toContainText("Claude models use Anthropic Messages, the others Chat Completions");
    await sheet.getByRole("button", { name: "Done" }).click();
    await expect(sheet).toBeHidden();
    await expect(page.locator(".mrow", { hasText: "Acme Gateway" })).toContainText(host);
    expect(read("models.toml")).toContain(address);
  });

  await test.step("a model nothing describes is told which model it is like", async () => {
    await page.locator(".mrow", { hasText: "Acme Gateway" }).getByRole("button", { name: "Manage Models" }).click();
    const manage = page.getByRole("dialog", { name: /Acme Gateway/ });
    const house = manage.locator(".mm-row", { hasText: "house-model-7" });
    await expect(house).toContainText("Details unknown");
    await house.getByRole("button", { name: "Set Details" }).click();
    await house.getByLabel("Which model is it like").fill("gpt-4o");
    await house.locator(".mm-suggest-row").first().click();
    await expect(page.getByText("Saved", { exact: true })).toBeVisible();
    await expect(house).toContainText(/Like GPT-4o/);
    await expect(house).not.toContainText("Details unknown");
    expect(read("models.toml")).toMatch(/canonical = "openai\/gpt-4o/);

    await manage.getByText("Connection details").click();
    await expect(manage.locator(".plan-details dd").first()).toHaveText(address);
    await manage.getByRole("button", { name: "Check Again" }).click();
    await expect(page.getByText("Checked again")).toBeVisible();
    await manage.getByRole("button", { name: "Close" }).click();
  });

  await test.step("removed, it leaves the list and models.toml", async () => {
    const row = page.locator(".mrow", { hasText: "Acme Gateway" });
    await row.getByRole("button", { name: "Remove", exact: true }).click();
    await expect(row).toContainText("Its models leave the menu");
    await expect(row.getByRole("button", { name: "Cancel" })).toBeVisible();
    await row.getByRole("button", { name: "Remove", exact: true }).click();
    await expect(row).toBeHidden();
    expect(read("models.toml")).not.toContain(address);
  });
  expect(errors).toEqual([]);
});

// The Storage page against what is really in her home: files written there by kind, sized as
// the page should say them, and counted again when the page opens again.
test("the Storage page says where her data is and what it holds", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const put = (file: string, size: number) => {
    mkdirSync(path.dirname(path.join(site.home, file)), { recursive: true });
    writeFileSync(path.join(site.home, file), Buffer.alloc(size, "x"));
  };
  put("bots/e2e/files/report.md", 1_200_000);
  put("bots/e2e/files/site/index.html", 300_000);
  put("bots/e2e/memory/owner.md", 20_000);
  put("trash/sessions/2026/11/15/old.jsonl", 3_000_000);
  const row = (name: string) => page.locator(".st-row", { has: page.locator(".fn", { hasText: new RegExp(`^${name}$`) }) });

  await page.goto(site.url);
  await nav(page, "Storage");
  await expect(page.locator(".st-path")).toHaveText(site.home);
  await expect(page.getByText("Chosen with HER_HOME")).toBeVisible();
  await expect(page.getByText(/only copy of Her's assistants/)).toBeVisible();
  await expect(page.locator(".st-row")).toHaveCount(7);
  await expect(row("Files").locator(".st-size")).toHaveText("1.5 MB");
  await expect(row("Memory").locator(".st-size")).toHaveText("20 KB");
  await expect(row("Deleted Conversations").locator(".st-size")).toHaveText("3 MB");
  await expect(page.locator(".st-total")).toHaveText(/^\d[\d.]* MB in all$/);

  await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
  await page.getByRole("button", { name: "Copy Path" }).click();
  await expect(page.getByText("Path copied")).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(site.home);

  // More made meanwhile shows the next time the page opens.
  put("bots/e2e/files/deck.pptx", 2_500_000);
  await nav(page, "Models");
  await nav(page, "Storage");
  await expect(row("Files").locator(".st-size")).toHaveText("4 MB");
  expect(errors).toEqual([]);
});

test.describe("in Chinese", () => {
  test.use({ locale: "zh-CN" });
  test("context windows use the console language", async ({ page }) => {
    await page.goto(site.url);
    const manage = page.locator(".mrow", { hasText: "Mock" }).getByRole("button", { name: "管理模型" });
    await manage.click();
    const dialog = page.getByRole("dialog", { name: /Mock/ });
    await expect(dialog).toBeVisible();
    const setKey = dialog.getByRole("button", { name: "设置密钥…" });
    if (await setKey.isVisible()) {
      await setKey.click();
      const key = page.getByRole("dialog", { name: "设置密钥" });
      await key.getByLabel("API Key").fill("sk-e2e");
      await key.getByRole("button", { name: "保存" }).click();
      await expect(key).toBeHidden();
      await manage.click();
    }
    await expect(dialog.getByText(/上下文 20万/)).toBeVisible();

    const embedded = new URL(site.url);
    embedded.searchParams.set("lang", "en");
    await page.goto(embedded.href);
    await page.locator(".mrow", { hasText: "Mock" }).getByRole("button", { name: "Manage Models" }).click();
    await expect(page.getByRole("dialog").getByText(/200K context/)).toBeVisible();
  });

  test("the console speaks the browser's language", async ({ page }) => {
    await page.goto(site.url);
    await expect(page.getByRole("navigation", { name: "页面" }).getByRole("button", { name: "连接器" })).toBeVisible();
    await expect(page.locator("html")).toHaveAttribute("lang", "zh-CN");
    await page.getByRole("navigation", { name: "页面" }).getByRole("button", { name: "浏览器" }).click();
    await expect(page.locator(".yours")).toContainText(process.platform === "linux" ? "就在 Her 所在的那台 Linux 电脑上" : "就在 Her 所在的那台 Mac 电脑上");
  });
});

async function expectNoClippedConsoleControls(page: import("@playwright/test").Page, context: string) {
  const clipped = await page.evaluate(() => {
    const bad: string[] = [];
    for (const el of document.querySelectorAll<HTMLElement>("button, .frow > label, .frow > .fl, .seg button")) {
      const rect = el.getBoundingClientRect();
      if (rect.width === 0 || rect.height === 0) continue;
      const cs = getComputedStyle(el);
      if (cs.textOverflow === "ellipsis" || cs.overflowX === "auto" || cs.overflowX === "scroll") continue;
      if (el.scrollWidth > el.clientWidth + 2) {
        bad.push(`${el.tagName.toLowerCase()}.${el.className}: "${(el.textContent ?? "").trim().slice(0, 30)}" (${el.scrollWidth} > ${el.clientWidth})`);
      }
    }
    return bad;
  });
  expect(clipped, `clipped controls in ${context}`).toEqual([]);
}

test.describe("in Japanese", () => {
  test.use({ locale: "ja-JP" });
  test("the console speaks Japanese from browser locale and ?lang=ja without layout overflow", async ({ page }) => {
    await page.goto(site.url);
    const navBar = page.getByRole("navigation", { name: "ページ" });
    await expect(page.locator("html")).toHaveAttribute("lang", "ja");
    for (const label of ["モデル", "コネクタ", "スキル", "Web 検索", "ブラウザ", "ストレージ"]) {
      const btn = navBar.getByRole("button", { name: label, exact: true });
      await expect(btn).toBeVisible();
      await btn.click();
      await expectNoClippedConsoleControls(page, `ja console:${label}`);
    }
    await navBar.getByRole("button", { name: "ブラウザ" }).click();
    await expect(page.locator(".yours")).toContainText(process.platform === "linux" ? "Her が動作している Linux コンピュータ" : "Her が動作している Mac");

    const embedded = new URL(site.url);
    embedded.searchParams.set("lang", "ko");
    await page.goto(embedded.href);
    await expect(page.locator("html")).toHaveAttribute("lang", "ko");
    await expect(page.getByRole("navigation", { name: "페이지" }).getByRole("button", { name: "커넥터" })).toBeVisible();
  });
});

test.describe("in Korean", () => {
  test.use({ locale: "ko-KR" });
  test("the console speaks Korean from browser locale and ?lang=ko without layout overflow", async ({ page }) => {
    await page.goto(site.url);
    const navBar = page.getByRole("navigation", { name: "페이지" });
    await expect(page.locator("html")).toHaveAttribute("lang", "ko");
    for (const label of ["모델", "커넥터", "스킬", "웹 검색", "브라우저", "스토리지"]) {
      const btn = navBar.getByRole("button", { name: label, exact: true });
      await expect(btn).toBeVisible();
      await btn.click();
      await expectNoClippedConsoleControls(page, `ko console:${label}`);
    }
    await navBar.getByRole("button", { name: "브라우저" }).click();
    await expect(page.locator(".yours")).toContainText(process.platform === "linux" ? "Her가 실행 중인 Linux 컴퓨터" : "Her가 실행 중인 Mac");

    const embedded = new URL(site.url);
    embedded.searchParams.set("lang", "ja");
    await page.goto(embedded.href);
    await expect(page.locator("html")).toHaveAttribute("lang", "ja");
    await expect(page.getByRole("navigation", { name: "ページ" }).getByRole("button", { name: "コネクタ" })).toBeVisible();
  });
});

test.describe("in German", () => {
  test.use({ locale: "de-DE" });
  test("the console speaks German from browser locale and ?lang=de without layout overflow", async ({ page }) => {
    await page.goto(site.url);
    const navBar = page.getByRole("navigation", { name: "Seiten" });
    await expect(page.locator("html")).toHaveAttribute("lang", "de");
    for (const label of ["Modelle", "Konnektoren", "Skills", "Websuche", "Browser", "Speicher"]) {
      const btn = navBar.getByRole("button", { name: label, exact: true });
      await expect(btn).toBeVisible();
      await btn.click();
      await expectNoClippedConsoleControls(page, `de console:${label}`);
    }
    await navBar.getByRole("button", { name: "Browser" }).click();
    await expect(page.locator(".yours")).toContainText(process.platform === "linux" ? "auf dem Linux-Computer öffnen, auf dem Her läuft" : "auf dem Mac öffnen, auf dem Her läuft");

    const embedded = new URL(site.url);
    embedded.searchParams.set("lang", "de");
    await page.goto(embedded.href);
    await expect(page.locator("html")).toHaveAttribute("lang", "de");
    await expect(page.getByRole("navigation", { name: "Seiten" }).getByRole("button", { name: "Konnektoren" })).toBeVisible();
  });
});
