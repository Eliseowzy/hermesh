import { common, contextConstant } from '@kit.AbilityKit';
import { webview } from '@kit.ArkWeb';
import { connection } from '@kit.NetworkKit';
import { huks } from '@kit.UniversalKeystoreKit';
import { userAuth } from '@kit.UserAuthenticationKit';
import { pdfService } from '@kit.PDFKit';
import { fileIo as fs } from '@kit.CoreFileKit';
import { util } from '@kit.ArkTS';
import * as lab from 'libharmonylab.so';
import { labLog } from '../entryability/EntryAbility';

class GrammarBridge {
  private ctx: common.UIAbilityContext;
  private dec: util.TextDecoder = util.TextDecoder.create('utf-8');

  constructor(ctx: common.UIAbilityContext) {
    this.ctx = ctx;
  }

  read(name: string): string {
    if (!name || name.indexOf('..') >= 0) {
      return '';
    }
    try {
      const bytes = this.ctx.resourceManager.getRawFileContentSync('Highlighter/langs/' + name + '.json');
      return this.dec.decodeToString(bytes);
    } catch (_e) {
      return '';
    }
  }
}

class MdNode {
  kind: number = 0;
  a: number = 0;
  c: number = 0;
  literal: string | null = null;
  extra: string | null = null;
  kids: MdNode[] = [];
}

const SHARED_UTF8_DEC: util.TextDecoder = util.TextDecoder.create('utf-8');

class BufCursor {
  view: DataView;
  bytes: Uint8Array;
  pos: number = 0;

  constructor(ab: ArrayBuffer) {
    this.view = new DataView(ab);
    this.bytes = new Uint8Array(ab);
  }

  i32(): number {
    const v = this.view.getInt32(this.pos, true);
    this.pos += 4;
    return v;
  }

  str(): string | null {
    const n = this.i32();
    if (n < 0) return null;
    if (n === 0) return '';
    const sub = this.bytes.subarray(this.pos, this.pos + n);
    this.pos += n;
    return SHARED_UTF8_DEC.decodeToString(sub);
  }
}

function decodeMdTree(c: BufCursor): MdNode {
  const n = new MdNode();
  n.kind = c.i32();
  n.a = c.i32();
  n.c = c.i32();
  n.literal = c.str();
  n.extra = c.str();
  const count = c.i32();
  for (let i = 0; i < count; i++) {
    n.kids.push(decodeMdTree(c));
  }
  return n;
}

function countMdTree(n: MdNode): number {
  let c = 1;
  for (let i = 0; i < n.kids.length; i++) {
    c += countMdTree(n.kids[i]);
  }
  return c;
}

function buildMdSample(reps: number): Uint8Array {
  let s = '';
  for (let i = 0; i < reps; i++) {
    s += `## 第 ${i} 节 Section\n\n这是一段 **加粗** 和 *斜体* 的文字，带 \`行内代码\`、[链接](https://hermesh.io/docs?a=1) 和 emoji 😀🚀，"smart quotes" -- dashes... 再接一句比较长的话，让这一段有两三行那么长，接近真实回复里的段落。\n\n`
      + `- 列表项一，带 ~~删除线~~\n- [x] 已完成的任务\n- [ ] 未完成的任务\n  1. 嵌套的有序项\n  2. 第二项\n\n`
      + `\`\`\`go\nfunc main() {\n\tfmt.Println("你好", ${i})\n}\n\`\`\`\n\n`
      + `| 文件 | 改动 | 说明 |\n|---|:---:|---:|\n| a.go | 新增 | 入口 |\n| b.go | 修改 | 修了 \`nil\` |\n\n> 引用的一段话。\n\n`;
  }
  const enc = new util.TextEncoder();
  return enc.encodeInto(s);
}

@Entry
@Component
struct Index {
  @State statusText: string = 'Hermesh HarmonyOS M0 Lab';
  @StorageProp('labSeq') @Watch('onLabTrigger') labSeq: number = 0;

  private hlCtrl: webview.WebviewController = new webview.WebviewController();
  private diagCtrl: webview.WebviewController = new webview.WebviewController();
  private hlReady: boolean = false;
  private diagReady: boolean = false;
  private grammarBridge: GrammarBridge | null = null;
  private b64: util.Base64Helper = new util.Base64Helper();

  aboutToAppear(): void {
    const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
    this.grammarBridge = new GrammarBridge(ctx);
    const cmd = AppStorage.get<string>('labCmd') ?? '';
    if (cmd.length > 0) {
      setTimeout(() => { this.executeCmd(cmd); }, 300);
    }
  }

  onLabTrigger(): void {
    const cmd = AppStorage.get<string>('labCmd') ?? '';
    if (cmd.length > 0) {
      this.executeCmd(cmd);
    }
  }

  private async waitUntil(fn: () => boolean, timeoutMs: number): Promise<boolean> {
    const start = Date.now();
    while (Date.now() - start < timeoutMs) {
      if (fn()) return true;
      await new Promise<void>((r) => setTimeout(r, 50));
    }
    return fn();
  }

  private evalJs(ctrl: webview.WebviewController, script: string): Promise<string> {
    return new Promise<string>((resolve) => {
      try {
        ctrl.runJavaScript(script, (err, res) => {
          if (err) {
            resolve('__ERR__:' + JSON.stringify(err));
          } else {
            resolve(res ?? 'null');
          }
        });
      } catch (e) {
        resolve('__ERR__:' + JSON.stringify(e));
      }
    });
  }

  private async runProbe(ctx: common.UIAbilityContext): Promise<void> {
    const host = AppStorage.get<string>('dnsHost') ?? 'developer.huawei.com';
    const raw = lab.sandboxProbe(ctx.tempDir, host);
    labLog('PROBE_C ' + raw);

    try {
      const netHandle = connection.getDefaultNetSync();
      const props = connection.getConnectionPropertiesSync(netHandle);
      const caps = connection.getNetCapabilitiesSync(netHandle);
      const addrs: string[] = [];
      for (let i = 0; i < props.linkAddresses.length; i++) {
        addrs.push(props.linkAddresses[i].address.address + '/' + props.linkAddresses[i].prefixLength);
      }
      const dnsList: string[] = [];
      for (let i = 0; i < props.dnses.length; i++) {
        dnsList.push(props.dnses[i].address);
      }
      labLog(`PROBE_NETKIT netId=${netHandle.netId} iface=${props.interfaceName} addrs=${JSON.stringify(addrs)} dns=${JSON.stringify(dnsList)} bearers=${JSON.stringify(caps.bearerTypes)} caps=${JSON.stringify(caps.networkCap)}`);
    } catch (e) {
      labLog('PROBE_NETKIT err=' + JSON.stringify(e));
    }
  }

  private async ensureHuksFileKey(ctx: common.UIAbilityContext): Promise<Uint8Array> {
    const alias = 'hermesh_m0_file_key';
    const genProps: huks.HuksParam[] = [
      { tag: huks.HuksTag.HUKS_TAG_ALGORITHM, value: huks.HuksKeyAlg.HUKS_ALG_AES },
      { tag: huks.HuksTag.HUKS_TAG_KEY_SIZE, value: huks.HuksKeySize.HUKS_AES_KEY_SIZE_256 },
      { tag: huks.HuksTag.HUKS_TAG_PURPOSE, value: huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_ENCRYPT | huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_DECRYPT },
      { tag: huks.HuksTag.HUKS_TAG_BLOCK_MODE, value: huks.HuksCipherMode.HUKS_MODE_GCM },
      { tag: huks.HuksTag.HUKS_TAG_PADDING, value: huks.HuksKeyPadding.HUKS_PADDING_NONE },
    ];
    const t0 = Date.now();
    await huks.generateKeyItem(alias, { properties: genProps });

    const plainKey = new Uint8Array(32);
    for (let i = 0; i < 32; i++) plainKey[i] = (i * 17 + 9) & 0xff;
    const iv = new Uint8Array(12);
    for (let i = 0; i < 12; i++) iv[i] = i + 1;
    const aad = new Uint8Array([1, 2, 3, 4]);

    const encProps: huks.HuksParam[] = [
      { tag: huks.HuksTag.HUKS_TAG_ALGORITHM, value: huks.HuksKeyAlg.HUKS_ALG_AES },
      { tag: huks.HuksTag.HUKS_TAG_KEY_SIZE, value: huks.HuksKeySize.HUKS_AES_KEY_SIZE_256 },
      { tag: huks.HuksTag.HUKS_TAG_PURPOSE, value: huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_ENCRYPT },
      { tag: huks.HuksTag.HUKS_TAG_BLOCK_MODE, value: huks.HuksCipherMode.HUKS_MODE_GCM },
      { tag: huks.HuksTag.HUKS_TAG_PADDING, value: huks.HuksKeyPadding.HUKS_PADDING_NONE },
      { tag: huks.HuksTag.HUKS_TAG_NONCE, value: iv },
      { tag: huks.HuksTag.HUKS_TAG_ASSOCIATED_DATA, value: aad },
    ];
    const s1 = await huks.initSession(alias, { properties: encProps });
    const encRes = await huks.finishSession(s1.handle, { properties: encProps, inData: plainKey });
    const sealed = encRes.outData!;
    const tagBytes = sealed.subarray(sealed.length - 16);

    const decProps: huks.HuksParam[] = [
      { tag: huks.HuksTag.HUKS_TAG_ALGORITHM, value: huks.HuksKeyAlg.HUKS_ALG_AES },
      { tag: huks.HuksTag.HUKS_TAG_KEY_SIZE, value: huks.HuksKeySize.HUKS_AES_KEY_SIZE_256 },
      { tag: huks.HuksTag.HUKS_TAG_PURPOSE, value: huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_DECRYPT },
      { tag: huks.HuksTag.HUKS_TAG_BLOCK_MODE, value: huks.HuksCipherMode.HUKS_MODE_GCM },
      { tag: huks.HuksTag.HUKS_TAG_PADDING, value: huks.HuksKeyPadding.HUKS_PADDING_NONE },
      { tag: huks.HuksTag.HUKS_TAG_NONCE, value: iv },
      { tag: huks.HuksTag.HUKS_TAG_ASSOCIATED_DATA, value: aad },
      { tag: huks.HuksTag.HUKS_TAG_AE_TAG, value: tagBytes },
    ];
    const s2 = await huks.initSession(alias, { properties: decProps });
    const decRes = await huks.finishSession(s2.handle, { properties: decProps, inData: sealed.subarray(0, sealed.length - 16) });
    const unwrapped = decRes.outData!;
    let match = unwrapped.length === 32;
    for (let i = 0; i < 32 && match; i++) {
      if (unwrapped[i] !== plainKey[i]) match = false;
    }
    labLog(`HUKS_FILEKEY aes256_gcm_ms=${Date.now() - t0} sealed_len=${sealed.length} roundtrip_ok=${match} el2_dir=${ctx.filesDir}`);
    return unwrapped;
  }

  private async runHuks(ctx: common.UIAbilityContext): Promise<void> {
    await this.ensureHuksFileKey(ctx);

    // 1. P-256 ECDSA SHA-256 key creation, SPKI export, and 20-item batch signing benchmark
    const rootAlias = 'hermesh_m0_root_p256';
    const p256Props: huks.HuksParam[] = [
      { tag: huks.HuksTag.HUKS_TAG_ALGORITHM, value: huks.HuksKeyAlg.HUKS_ALG_ECC },
      { tag: huks.HuksTag.HUKS_TAG_KEY_SIZE, value: huks.HuksKeySize.HUKS_ECC_KEY_SIZE_256 },
      { tag: huks.HuksTag.HUKS_TAG_PURPOSE, value: huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_SIGN | huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_VERIFY },
      { tag: huks.HuksTag.HUKS_TAG_DIGEST, value: huks.HuksKeyDigest.HUKS_DIGEST_SHA256 },
    ];
    const tCreate = Date.now();
    await huks.generateKeyItem(rootAlias, { properties: p256Props });
    const createMs = Date.now() - tCreate;
    const exported = await huks.exportKeyItem(rootAlias, { properties: [] });
    const spkiB64 = this.b64.encodeToStringSync(exported.outData!);

    const signProps: huks.HuksParam[] = [
      { tag: huks.HuksTag.HUKS_TAG_ALGORITHM, value: huks.HuksKeyAlg.HUKS_ALG_ECC },
      { tag: huks.HuksTag.HUKS_TAG_KEY_SIZE, value: huks.HuksKeySize.HUKS_ECC_KEY_SIZE_256 },
      { tag: huks.HuksTag.HUKS_TAG_PURPOSE, value: huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_SIGN },
      { tag: huks.HuksTag.HUKS_TAG_DIGEST, value: huks.HuksKeyDigest.HUKS_DIGEST_SHA256 },
    ];
    const msgBytes = new util.TextEncoder().encodeInto('hermesh-m0-sign-payload');
    let firstSigB64 = '';
    const tBatch = Date.now();
    for (let i = 0; i < 20; i++) {
      const sh = await huks.initSession(rootAlias, { properties: signProps });
      const sr = await huks.finishSession(sh.handle, { properties: signProps, inData: msgBytes });
      if (i === 0) firstSigB64 = this.b64.encodeToStringSync(sr.outData!);
    }
    const batch20Ms = Date.now() - tBatch;
    labLog(`HUKS_P256 create_ms=${createMs} spki_len=${exported.outData!.length} batch20_ms=${batch20Ms} spki_b64=${spkiB64} sig0_b64=${firstSigB64}`);

    // 2. Check UserIAM status & User-Auth gated HUKS P-256 key (Timestamp 5s AuthToken mode)
    let pinStatus = 'enrolled';
    try {
      userAuth.getAvailableStatus(userAuth.UserAuthType.PIN, userAuth.AuthTrustLevel.ATL2);
    } catch (e) {
      pinStatus = 'err:' + JSON.stringify(e);
    }

    const authAlias = 'hermesh_m0_auth_root';
    const authGenProps: huks.HuksParam[] = [
      { tag: huks.HuksTag.HUKS_TAG_ALGORITHM, value: huks.HuksKeyAlg.HUKS_ALG_ECC },
      { tag: huks.HuksTag.HUKS_TAG_KEY_SIZE, value: huks.HuksKeySize.HUKS_ECC_KEY_SIZE_256 },
      { tag: huks.HuksTag.HUKS_TAG_PURPOSE, value: huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_SIGN },
      { tag: huks.HuksTag.HUKS_TAG_DIGEST, value: huks.HuksKeyDigest.HUKS_DIGEST_SHA256 },
      { tag: huks.HuksTag.HUKS_TAG_USER_AUTH_TYPE, value: huks.HuksUserAuthType.HUKS_USER_AUTH_TYPE_PIN | huks.HuksUserAuthType.HUKS_USER_AUTH_TYPE_FINGERPRINT | huks.HuksUserAuthType.HUKS_USER_AUTH_TYPE_FACE },
      { tag: huks.HuksTag.HUKS_TAG_KEY_AUTH_ACCESS_TYPE, value: huks.HuksAuthAccessType.HUKS_AUTH_ACCESS_INVALID_CLEAR_PASSWORD },
      { tag: huks.HuksTag.HUKS_TAG_CHALLENGE_TYPE, value: huks.HuksChallengeType.HUKS_CHALLENGE_TYPE_NONE },
      { tag: huks.HuksTag.HUKS_TAG_AUTH_TIMEOUT, value: 5 },
    ];
    try {
      await huks.generateKeyItem(authAlias, { properties: authGenProps });
      // Attempt signing without AuthToken: must be rejected!
      try {
        const sNoAuth = await huks.initSession(authAlias, { properties: signProps });
        await huks.finishSession(sNoAuth.handle, { properties: signProps, inData: msgBytes });
        labLog(`HUKS_AUTH_GATE pin=${pinStatus} auth_key_created=true unauth_sign=UNEXPECTED_OK`);
      } catch (se) {
        labLog(`HUKS_AUTH_GATE pin=${pinStatus} auth_key_created=true unauth_sign_refused=${JSON.stringify(se)}`);
      }
    } catch (ge) {
      labLog(`HUKS_AUTH_GATE pin=${pinStatus} auth_key_create_refused_without_pin=${JSON.stringify(ge)}`);
    }
  }

  private async runMd(): Promise<void> {
    for (const reps of [1, 8, 120]) {
      const src = buildMdSample(reps);
      const n = reps === 120 ? 30 : 200;
      for (let i = 0; i < 10; i++) {
        decodeMdTree(new BufCursor(lab.mdParseBuffer(src)));
      }
      const cStats = lab.mdParseOnly(src, n) as string;
      let decodedNodes = 0;
      const tStart = Date.now();
      for (let i = 0; i < n; i++) {
        const ab = lab.mdParseBuffer(src);
        const root = decodeMdTree(new BufCursor(ab));
        if (i === 0) decodedNodes = countMdTree(root);
      }
      const meanFullUs = ((Date.now() - tStart) * 1000) / n;
      labLog(`MD c=${cStats} arkts_nodes=${decodedNodes} n=${n} full_arkts_mean_us=${meanFullUs.toFixed(1)}`);
    }
    const streamDoc = SHARED_UTF8_DEC.decodeToString(buildMdSample(8));
    const enc = new util.TextEncoder();
    let parses = 0;
    const tS = Date.now();
    for (let end = 40; end < streamDoc.length; end += 40) {
      const part = enc.encodeInto(streamDoc.substring(0, end));
      decodeMdTree(new BufCursor(lab.mdParseBuffer(part)));
      parses++;
    }
    const streamTotalMs = Date.now() - tS;
    labLog(`MD_STREAM bytes=${streamDoc.length} parses=${parses} total_ms=${streamTotalMs} mean_us=${((streamTotalMs * 1000) / parses).toFixed(1)}`);
  }

  private async runOffice(ctx: common.UIAbilityContext): Promise<void> {
    const docx = ctx.resourceManager.getRawFileContentSync('office/report.docx');
    const pptx = ctx.resourceManager.getRawFileContentSync('office/editor.pptx');
    const xlsx = ctx.resourceManager.getRawFileContentSync('office/structure_model.xlsx');
    const res = lab.officeBench(docx, pptx, xlsx);
    labLog('OFFICE ' + res);
  }

  private async runMath(ctx: common.UIAbilityContext): Promise<void> {
    const otf = ctx.resourceManager.getRawFileContentSync('latinmodern-math.otf');
    const res = lab.freetypeBench(otf);
    labLog('MATH_FREETYPE ' + res);
  }

  private async runVideo(ctx: common.UIAbilityContext): Promise<void> {
    const h264 = ctx.resourceManager.getRawFileContentSync('screen.h264');
    const rNormal = await lab.videoDecodeBench(h264, false);
    labLog('VIDEO_AVCODEC ' + rNormal);
    const rLow = await lab.videoDecodeBench(h264, true);
    labLog('VIDEO_AVCODEC ' + rLow);
  }

  private async runShiki(ctx: common.UIAbilityContext): Promise<void> {
    const ok = await this.waitUntil(() => this.hlReady, 10000);
    if (!ok) {
      labLog('SHIKI error: hlWeb not ready');
      return;
    }
    const ua = await this.evalJs(this.hlCtrl, 'navigator.userAgent');
    const dec = util.TextDecoder.create('utf-8');
    const script = dec.decodeToString(ctx.resourceManager.getRawFileContentSync('Highlighter/highlighter.js'));
    await this.evalJs(this.hlCtrl, 'globalThis.readLanguage = (id) => HermeshGrammars.read(id); 1');
    const loaded = await this.evalJs(this.hlCtrl, script + '; typeof Highlighter === "object" && typeof Highlighter.highlight === "function"');
    labLog(`SHIKI_INIT ua=${ua} loaded=${loaded}`);

    const idxJson = dec.decodeToString(ctx.resourceManager.getRawFileContentSync('Highlighter/langs/index.json'));
    const langMap = JSON.parse(idxJson) as Record<string, string>;
    // Test unique canonical language files (242 languages)
    const uniqueFiles = new Set<string>();
    const langs: string[] = [];
    const keys = Object.keys(langMap);
    for (let i = 0; i < keys.length; i++) {
      const k = keys[i];
      const f = langMap[k];
      if (!uniqueFiles.has(f)) {
        uniqueFiles.add(f);
        langs.push(k);
      }
    }

    // 1. Cold TypeScript (6 lines) + Warm TypeScript (240 lines)
    const ts6 = 'interface User { id: number; name: string }\nfunction greet(u: User): string {\n  return `Hello ${u.name}`;\n}\nconst x: User = { id: 1, name: "Hermesh" };\nconsole.log(greet(x));';
    const tCold = Date.now();
    const coldOut = await this.evalJs(this.hlCtrl, `Highlighter.highlight(${JSON.stringify(ts6)}, "typescript")`);
    const coldMs = Date.now() - tCold;

    let ts240 = '';
    for (let i = 0; i < 40; i++) ts240 += ts6 + '\n';
    const tWarm = Date.now();
    const warmOut = await this.evalJs(this.hlCtrl, `Highlighter.highlight(${JSON.stringify(ts240)}, "typescript")`);
    const warmMs = Date.now() - tWarm;

    // 2. Run all 242 unique languages in one batch inside ArkWeb V8
    const sample = 'function demo(x) { return x + 1; } // comment "str" 123\n';
    const tAll = Date.now();
    const allRes = await this.evalJs(
      this.hlCtrl,
      `(() => {
        const langs = ${JSON.stringify(langs)};
        const code = ${JSON.stringify(sample)};
        let ok = 0, failed = [];
        for (const l of langs) {
          try {
            const r = Highlighter.highlight(code, l);
            if (r && r.length > 2) ok++;
            else failed.push(l);
          } catch (e) {
            failed.push(l + ':' + String(e));
          }
        }
        return JSON.stringify({ total: langs.length, ok, failed });
      })()`
    );
    const allMs = Date.now() - tAll;
    const statsAfter = lab.procStats();
    labLog(`SHIKI_BENCH cold_ts6_ms=${coldMs} cold_len=${coldOut.length} warm_ts240_ms=${warmMs} warm_len=${warmOut.length} all242_ms=${allMs} all242=${allRes} proc=${statsAfter}`);
  }

  private async runDiagram(ctx: common.UIAbilityContext): Promise<void> {
    const ok = await this.waitUntil(() => this.diagReady, 10000);
    if (!ok) {
      labLog('DIAGRAM error: diagWeb not ready');
      return;
    }
    let big = 'flowchart LR\n';
    for (let i = 0; i < 40; i++) {
      big += `  n${i}[节点 ${i} step] --> n${(i * 7 + 3) % 40}\n`;
    }
    const cases: string[][] = [
      ['flow', 'flowchart TD\n  A[手机 App] -->|签名请求| B(内核)\n  B --> C{已配对?}\n  C -->|是| D[经 relay 连到机器]\n  C -->|否| E[显示配对码]'],
      ['seq', 'sequenceDiagram\n  participant P as 手机\n  participant R as Relay\n  participant M as Mac\n  P->>R: RequestJoin\n  M-->>P: 批准配对'],
      ['big', big],
    ];

    for (let i = 0; i < cases.length; i++) {
      const name = cases[i][0];
      const src = cases[i][1];
      const tJs = Date.now();
      await this.evalJs(this.diagCtrl, `window.__r = null; draw(${JSON.stringify(src)}, false).then(r => window.__r = JSON.stringify(r)).catch(e => window.__r = JSON.stringify({error: String(e)})); 1`);
      let rawAns = 'null';
      const deadline = Date.now() + 10000;
      while (Date.now() < deadline) {
        const v = await this.evalJs(this.diagCtrl, 'window.__r');
        if (v !== 'null' && v !== '') {
          rawAns = v;
          break;
        }
        await new Promise<void>((r) => setTimeout(r, 16));
      }
      const jsMs = Date.now() - tJs;
      let parsedStr = rawAns;
      try {
        parsedStr = JSON.parse(rawAns) as string;
      } catch (_e) {}
      const dim = JSON.parse(parsedStr) as Record<string, number>;
      const w = dim['width'] ?? 400;
      const h = dim['height'] ?? 300;

      // Export vector PDF via WebviewController.createPdf
      const pdfCfg: webview.PdfConfiguration = {
        width: Math.max(2, w / 96.0 + 0.2),
        height: Math.max(2, h / 96.0 + 0.2),
        marginTop: 0,
        marginBottom: 0,
        marginLeft: 0,
        marginRight: 0,
        scale: 1.0,
      };
      const tPdf = Date.now();
      const pdfData = await this.diagCtrl.createPdf(pdfCfg);
      const pdfBytes = pdfData.pdfArrayBuffer();
      const pdfMs = Date.now() - tPdf;

      // Check if true vector PDF (contains /Font and no raster /Subtype /Image)
      const latin = util.TextDecoder.create('iso-8859-1').decodeToString(pdfBytes);
      const hasFont = latin.indexOf('/Font') >= 0;
      const hasImage = latin.indexOf('/Subtype /Image') >= 0;

      const pdfPath = ctx.tempDir + '/diag-' + name + '.pdf';
      const f = fs.openSync(pdfPath, fs.OpenMode.CREATE | fs.OpenMode.TRUNC | fs.OpenMode.READ_WRITE);
      fs.writeSync(f.fd, pdfBytes.buffer);
      fs.closeSync(f);

      // Rasterize via @kit.PDFKit at 4x
      const tRas = Date.now();
      const doc = new pdfService.PdfDocument();
      const loadRc = doc.loadDocument(pdfPath);
      const pages = doc.getPageCount();
      let pmW = 0;
      let pmH = 0;
      if (pages > 0) {
        const page = doc.getPage(0);
        const pm = page.getPagePixelMap();
        const info = await pm.getImageInfo();
        pmW = info.size.width;
        pmH = info.size.height;
        pm.release();
      }
      doc.releaseDocument();
      const rasMs = Date.now() - tRas;

      labLog(`DIAGRAM name=${name} css=${w}x${h} js_ms=${jsMs} createPdf_ms=${pdfMs} pdf_bytes=${pdfBytes.length} vector_font=${hasFont} raster_img=${hasImage} pdfkit_rc=${loadRc} pages=${pages} raster_px=${pmW}x${pmH} raster_ms=${rasMs}`);
    }
  }

  private async runCore(ctx: common.UIAbilityContext, benchStreams: boolean): Promise<void> {
    const bundleDir = ctx.bundleCodeDir + '/libs/arm64';
    ctx.area = contextConstant.AreaMode.EL2;
    const dataDir = ctx.filesDir + '/Hermesh';
    try { fs.mkdirSync(dataDir); } catch (_e) {}
    const fileKey = await this.ensureHuksFileKey(ctx);
    const rawCert = AppStorage.get<string>('sslCertFile') ?? '';
    const sslCert = rawCert.length > 0 ? rawCert : '/etc/ssl/certs/cacert.pem';
    const startedJson = lab.coreLoadAndStart(bundleDir, dataDir, fileKey, sslCert);
    labLog('CORE_START ' + startedJson);
    if (startedJson.indexOf('"error"') >= 0 && startedJson.indexOf('"dlopen:') >= 0) {
      return;
    }

    // Unary benchmarks: C-only AND full ArkTS -> Node-API -> C -> Go -> ArkTS
    const cStatus = lab.coreUnaryBench('GetStatus', 200);
    const cMachines = lab.coreUnaryBench('ListMachines', 200);
    const empty = new Uint8Array(0);
    const arkDur: number[] = [];
    let outBytes = 0;
    for (let i = 0; i < 200; i++) {
      const t0 = Date.now();
      const ab = lab.coreUnary('GetStatus', empty, 5000);
      arkDur.push((Date.now() - t0) * 1000);
      outBytes = ab.byteLength;
    }
    const tLoop = Date.now();
    for (let i = 0; i < 1000; i++) {
      lab.coreUnary('GetStatus', empty, 5000);
    }
    const arkMeanUs = ((Date.now() - tLoop) * 1000) / 1000.0;
    labLog(`CORE_UNARY c_status=${cStatus} c_machines=${cMachines} arkts_1000_mean_us=${arkMeanUs.toFixed(1)} bytes=${outBytes}`);

    if (benchStreams) {
      // Real Watch streams: 1, 20, 100 concurrent streams read by C pthreads + TSFN
      for (const n of [1, 20, 100]) {
        let jsFrames = 0;
        const r = await lab.coreWatchStreamsBench(n, 1500, (_ab: ArrayBuffer) => { jsFrames++; });
        labLog(`CORE_STREAMS ${r} js_cb_frames=${jsFrames}`);
      }
      // Synthetic N7 high-rate stream benchmark: 20 streams x 30fps and 20 streams x 200fps
      for (const fps of [30, 200]) {
        let cbCount = 0;
        const sr = await lab.synthStreamsBench(20, fps, 4, (_ab: ArrayBuffer) => { cbCount++; });
        labLog(`SYNTH_N7 ${sr} arkts_received=${cbCount}`);
      }
    }
    labLog('CORE_PROC ' + lab.procStats());
  }

  private async runHuksE2eCreate(): Promise<void> {
    const alias = 'hermesh_e2e_root_p256';
    const props: huks.HuksParam[] = [
      { tag: huks.HuksTag.HUKS_TAG_ALGORITHM, value: huks.HuksKeyAlg.HUKS_ALG_ECC },
      { tag: huks.HuksTag.HUKS_TAG_KEY_SIZE, value: huks.HuksKeySize.HUKS_ECC_KEY_SIZE_256 },
      { tag: huks.HuksTag.HUKS_TAG_PURPOSE, value: huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_SIGN | huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_VERIFY },
      { tag: huks.HuksTag.HUKS_TAG_DIGEST, value: huks.HuksKeyDigest.HUKS_DIGEST_SHA256 },
    ];
    const t0 = Date.now();
    await huks.generateKeyItem(alias, { properties: props });
    const createMs = Date.now() - t0;
    const exported = await huks.exportKeyItem(alias, { properties: [] });
    const spkiB64 = this.b64.encodeToStringSync(exported.outData!);
    labLog(`HUKS_CREATED create_ms=${createMs} len=${exported.outData!.length} spki=${spkiB64}`);
  }

  private async runHuksE2eSign(): Promise<void> {
    const alias = 'hermesh_e2e_root_p256';
    const tag = AppStorage.get<string>('huksTag') ?? 'b0';
    const msgsCsv = AppStorage.get<string>('huksMsgs') ?? '';
    const parts = msgsCsv.length > 0 ? msgsCsv.split(',') : [];
    const signProps: huks.HuksParam[] = [
      { tag: huks.HuksTag.HUKS_TAG_ALGORITHM, value: huks.HuksKeyAlg.HUKS_ALG_ECC },
      { tag: huks.HuksTag.HUKS_TAG_KEY_SIZE, value: huks.HuksKeySize.HUKS_ECC_KEY_SIZE_256 },
      { tag: huks.HuksTag.HUKS_TAG_PURPOSE, value: huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_SIGN },
      { tag: huks.HuksTag.HUKS_TAG_DIGEST, value: huks.HuksKeyDigest.HUKS_DIGEST_SHA256 },
    ];
    const t0 = Date.now();
    for (let i = 0; i < parts.length; i++) {
      const msgBytes = this.b64.decodeSync(parts[i]);
      const sh = await huks.initSession(alias, { properties: signProps });
      const sr = await huks.finishSession(sh.handle, { properties: signProps, inData: msgBytes });
      const sigB64 = this.b64.encodeToStringSync(sr.outData!);
      labLog(`HUKS_SIG tag=${tag} i=${i} b64=${sigB64}`);
    }
    labLog(`HUKS_BATCH tag=${tag} count=${parts.length} sign_ms=${Date.now() - t0}`);
  }

  private async executeCmd(cmd: string): Promise<void> {
    const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
    this.statusText = 'Running: ' + cmd;
    try {
      if (cmd === 'probe') {
        await this.runProbe(ctx);
      } else if (cmd === 'huks') {
        await this.runHuks(ctx);
      } else if (cmd === 'huks_create') {
        await this.runHuksE2eCreate();
      } else if (cmd === 'huks_sign') {
        await this.runHuksE2eSign();
      } else if (cmd === 'md') {
        await this.runMd();
      } else if (cmd === 'office') {
        await this.runOffice(ctx);
      } else if (cmd === 'math') {
        await this.runMath(ctx);
      } else if (cmd === 'video') {
        await this.runVideo(ctx);
      } else if (cmd === 'shiki') {
        await this.runShiki(ctx);
      } else if (cmd === 'diagram') {
        await this.runDiagram(ctx);
      } else if (cmd === 'core') {
        await this.runCore(ctx, true);
      } else if (cmd === 'core_only') {
        await this.runCore(ctx, false);
      } else if (cmd === 'pause') {
        labLog('CORE_OP pause_ms=' + lab.coreControl('pause').toFixed(2));
      } else if (cmd === 'resume') {
        labLog('CORE_OP resume_ms=' + lab.coreControl('resume').toFixed(2));
      } else if (cmd === 'network') {
        labLog('CORE_OP network_ms=' + lab.coreControl('networkChanged').toFixed(2));
      } else if (cmd === 'path') {
        labLog('CORE_OP path_ms=' + lab.coreControl('pathChanged').toFixed(2));
      } else if (cmd === 'all_local') {
        await this.runProbe(ctx);
        await this.runHuks(ctx);
        await this.runMd();
        await this.runOffice(ctx);
        await this.runMath(ctx);
        await this.runVideo(ctx);
        await this.runShiki(ctx);
        await this.runDiagram(ctx);
        await this.runCore(ctx, true);
      }
      labLog('DID ' + cmd);
      this.statusText = 'Done: ' + cmd;
    } catch (e) {
      labLog('ERR ' + cmd + ' ' + JSON.stringify(e) + ' ' + String(e));
      this.statusText = 'Err: ' + cmd;
    }
  }

  // R7: Native Text selection + custom context menu ("回复" / "标记") without clipboard hijacking
  @State selectedQuote: string = '';
  private sampleMsg: string = '这是一条用于测试鸿蒙原生原地划词选择（onTextSelectionChange + editMenuOptions）的会话消息。';
  private selStart: number = 0;
  private selEnd: number = 0;

  onCreateMenu = (menuItems: Array<TextMenuItem>): Array<TextMenuItem> => {
    const custom: Array<TextMenuItem> = [
      { content: '回复', id: TextMenuItemId.of('hermesh_reply') },
      { content: '标记', id: TextMenuItemId.of('hermesh_mark') },
    ];
    return custom.concat(menuItems);
  };

  onMenuItemClick = (menuItem: TextMenuItem, textRange: TextRange): boolean => {
    const picked = this.sampleMsg.substring(textRange.start ?? this.selStart, textRange.end ?? this.selEnd);
    if (menuItem.id.equals(TextMenuItemId.of('hermesh_reply'))) {
      this.selectedQuote = 'REPLY:' + picked;
      labLog('QUOTE_MENU action=reply range=' + textRange.start + '..' + textRange.end + ' words=' + picked);
      return true;
    }
    if (menuItem.id.equals(TextMenuItemId.of('hermesh_mark'))) {
      this.selectedQuote = 'MARK:' + picked;
      labLog('QUOTE_MENU action=mark range=' + textRange.start + '..' + textRange.end + ' words=' + picked);
      return true;
    }
    return false;
  };

  build() {
    Column({ space: 8 }) {
      Text(this.statusText).fontSize(16).fontWeight(FontWeight.Bold).id('lab_status')

      // R8 Surface for XComponent + OH_VideoDecoder H.264 rendering
      XComponent({
        id: 'screen_xcomp',
        type: XComponentType.SURFACE,
        libraryname: 'harmonylab'
      })
        .width(320)
        .height(180)
        .id('screen_xcomp')

      // R7 Selectable Text with native custom menu
      Text(this.sampleMsg)
        .fontSize(14)
        .copyOption(CopyOptions.LocalDevice)
        .onTextSelectionChange((start: number, end: number) => {
          this.selStart = start;
          this.selEnd = end;
        })
        .editMenuOptions({
          onCreateMenu: this.onCreateMenu,
          onMenuItemClick: this.onMenuItemClick
        })
        .id('quote_text')

      // Hidden ArkWeb for R1 Shiki 242-language highlighting
      Web({ src: 'about:blank', controller: this.hlCtrl })
        .width(10)
        .height(10)
        .opacity(0.01)
        .javaScriptAccess(true)
        .fileAccess(false)
        .onlineImageAccess(false)
        .javaScriptProxy({
          object: this.grammarBridge,
          name: 'HermeshGrammars',
          methodList: ['read'],
          controller: this.hlCtrl
        })
        .onPageEnd(() => {
          this.hlReady = true;
          labLog('WEB_READY highlighter');
        })

      // Hidden ArkWeb for R4 Mermaid diagram + createPdf vector export
      Web({ src: 'https://diagram.invalid/index.html', controller: this.diagCtrl })
        .width(800)
        .height(600)
        .opacity(0.01)
        .javaScriptAccess(true)
        .fileAccess(false)
        .onlineImageAccess(false)
        .onInterceptRequest((event) => {
          if (!event) return null;
          const url = event.request.getRequestUrl();
          if (url.startsWith('https://diagram.invalid/')) {
            const path = url.replace('https://diagram.invalid/', '');
            if (path === 'index.html' || path === 'mermaid.min.js') {
              try {
                const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
                const bytes = ctx.resourceManager.getRawFileContentSync('Diagram/' + path);
                const resp = new WebResourceResponse();
                resp.setResponseData(bytes.buffer);
                resp.setResponseEncoding('utf-8');
                resp.setResponseMimeType(path.endsWith('.js') ? 'text/javascript' : 'text/html');
                resp.setResponseCode(200);
                resp.setReasonMessage('OK');
                return resp;
              } catch (_e) {}
            }
          }
          const nf = new WebResourceResponse();
          nf.setResponseData('Not Found');
          nf.setResponseEncoding('utf-8');
          nf.setResponseMimeType('text/plain');
          nf.setResponseCode(404);
          nf.setReasonMessage('Not Found');
          return nf;
        })
        .onPageEnd(() => {
          this.diagReady = true;
          labLog('WEB_READY diagram');
        })
    }
    .width('100%')
    .height('100%')
    .padding(12)
  }
}
