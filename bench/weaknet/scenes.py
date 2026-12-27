#!/usr/bin/env python3
"""Makes the pictures the weak-network lab sends: real pages of this repository, as a Mac's screen shows them after
capture has made it 1920 wide (1728x1080 points at 2x). Nothing of anyone's own screen is in them.

    python3 bench/weaknet/scenes.py <output folder>
"""
import html, json, os, re, shutil, subprocess, sys, tempfile

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "../.."))
CHROME = os.environ.get("CHROME", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")
OUT = os.path.abspath(sys.argv[1])
os.makedirs(OUT, exist_ok=True)


def code_page(path, first, last):
    lines = open(os.path.join(ROOT, path), encoding="utf-8").read().split("\n")[first:last]
    out = []
    for n, line in enumerate(lines, first + 1):
        s = html.escape(line, quote=False)
        if s.strip().startswith("//"):
            s = f'<i style="color:#6a9955">{s}</i>'
        else:
            s = re.sub(r'("[^"]*")', r'<b style="color:#ce9178">\1</b>', s)
            s = re.sub(r"\b(func|return|if|else|for|range|var|const|type|struct|defer|go|select|case|import|package)\b", r'<b style="color:#c586c0">\1</b>', s)
        out.append(f'<b style="color:#858585">{n:4d}  </b>{s}')
    return f"<meta charset=utf-8><style>body{{margin:0;background:#1e1e1e;color:#d4d4d4}}b,i{{font-weight:400;font-style:normal}}pre{{margin:10px 16px;font:13px/18px Menlo;white-space:pre}}</style><pre>{chr(10).join(out)}</pre>"


def text_page(path):
    s = html.escape(open(os.path.join(ROOT, path), encoding="utf-8").read(), quote=False)
    s = re.sub(r"^#+ (.*)$", r"<h2>\1</h2>", s, flags=re.M)
    s = re.sub(r"\*\*(.+?)\*\*", r"<b>\1</b>", s)
    paras = "".join(p if p.startswith("<h2>") else f"<p>{p}</p>" for p in re.split(r"\n\s*\n", s))
    return f"<meta charset=utf-8><style>body{{margin:24px 200px;font:15px/1.65 -apple-system,PingFang SC;color:#1d1d1f;background:#fff}}</style>{paras}"


RUNS = """
setTimeout(() => {
  const t = [], b = [], seen = (e) => { const s = getComputedStyle(e); return s.visibility !== 'hidden' && +s.opacity > 0.1; };
  for (const e of document.querySelectorAll('*')) {
    const c = getComputedStyle(e).backgroundColor, r = e.getBoundingClientRect();
    if (c !== 'rgba(0, 0, 0, 0)' && r.width > 2 && r.height > 2 && r.top < innerHeight && seen(e)) b.push([Math.round(r.left), Math.round(r.top), Math.round(r.width), Math.round(r.height), c.replace(/[^0-9.,]/g, '')]);
  }
  const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT), g = document.createRange();
  while (w.nextNode()) {
    const n = w.currentNode, s = getComputedStyle(n.parentElement);
    if (!n.data.trim() || !seen(n.parentElement) || /SCRIPT|STYLE/.test(n.parentElement.tagName)) continue;
    let run = '', x = 0, y = -1, h = 0, end = 0;
    const put = () => { if (run.trim() && y < innerHeight && y > -h) t.push([Math.round(x * 10) / 10, Math.round(y * 10) / 10, Math.round((end - x) * 10) / 10, Math.round(h), parseFloat(s.fontSize), +s.fontWeight, /mono|menlo|courier/i.test(s.fontFamily) ? 1 : 0, s.color.replace(/[^0-9.,]/g, ''), run.replace(/\\s+$/, '')]); run = ''; };
    for (let i = 0; i < n.data.length; i++) {
      g.setStart(n, i); g.setEnd(n, i + 1);
      const r = g.getClientRects()[0];
      if (!r || !r.width) continue;
      if (Math.abs(r.top - y) > 3) { put(); x = r.left; y = r.top; h = r.height; }
      if (run || n.data[i].trim()) { if (!run) x = r.left; run += n.data[i]; if (n.data[i].trim()) end = r.right; }
    }
    put();
  }
  const o = document.createElement('pre'); o.textContent = 'RUNS[[' + JSON.stringify({ b, t }) + ']]RUNS'; document.body.appendChild(o);
}, 1500);
"""
tmp = tempfile.mkdtemp()


def page(name, content):
    p = os.path.join(tmp, name + ".html")
    open(p, "w", encoding="utf-8").write(content)
    return p


SCENES = {
    # name: (page, height in points)
    "code1": (page("code1", code_page("internal/screen/rtc.go", 0, 60)), 1080),
    "code2": (page("code2", code_page("internal/screen/viewer.go", 90, 150)), 1080),
    "doc": (page("doc", text_page("README.zh-CN.md")), 1080),
    "ui1": (os.path.join(ROOT, "docs/session-page-mac-demo.html"), 1080),
    "ui2": (os.path.join(ROOT, "docs/overview-usage-mac-demo.html"), 1080),
    "long": (page("long", code_page("internal/screen/host.go", 200, 420)), 3960),
}


def shot(out, src, width, height, scale="1", clear=False):
    with tempfile.TemporaryDirectory() as profile:
        subprocess.run([CHROME, "--headless=new", "--disable-gpu", "--hide-scrollbars", "--no-first-run", f"--user-data-dir={profile}", "--allow-file-access-from-files",
                        f"--force-device-scale-factor={scale}", f"--window-size={width},{height}", "--virtual-time-budget=3000"] + (["--default-background-color=00000000"] if clear else []) +
                       [f"--screenshot={out}", "file://" + src], check=True, stderr=subprocess.DEVNULL, stdout=subprocess.DEVNULL, timeout=60)


# The everyday scripts (lab/script.swift: desk, shell, web): a desktop with its windows, a terminal's lines, a page with pictures.
WALL = "/System/Library/Desktop Pictures/"
pics = {}
for n in ["Big Sur Mountains", "Big Sur Coastline", "Catalina Rock", "Mac Blue"]:
    src = next((p for p in (WALL + n + ".heic", WALL + ".thumbnails/" + n + ".heic") if os.path.exists(p)), WALL + "Mac Blue.heic")
    pics[n] = os.path.join(tmp, n.replace(" ", "") + ".jpg")
    subprocess.run(["sips", "-s", "format", "jpeg", "-Z", "1920", src, "--out", pics[n]], check=True, stdout=subprocess.DEVNULL)
FONT = "font:14.5px/1.55 -apple-system,PingFang SC;color:#1d1d1f"
WINDOW = "position:absolute;left:40px;top:30px;right:40px;bottom:50px;background:#fff;border-radius:11px;overflow:hidden;box-shadow:0 14px 34px rgba(0,0,0,.42);" + FONT
BAR = '<div style="height:40px;background:#ececec;border-bottom:1px solid #d0d0d0;display:flex;align-items:center;gap:8px;padding:0 14px"><i style="width:12px;height:12px;border-radius:6px;background:#ff5f57"></i><i style="width:12px;height:12px;border-radius:6px;background:#febc2e"></i><i style="width:12px;height:12px;border-radius:6px;background:#28c840"></i><b style="margin-left:12px">%s</b></div>'
readme = [l for l in open(os.path.join(ROOT, "README.zh-CN.md"), encoding="utf-8").read().split("\n") if len(l) > 30 and l[0] not in "<![|"]
notes = "".join(f"<p style='margin:0 0 10px'>{html.escape(l)}</p>" for l in readme[:14])
sidebar = "".join(f"<div style='padding:7px 12px;border-radius:6px;{'background:#3b82f6;color:#fff' if i == 1 else ''}'>{t}</div>" for i, t in enumerate(["全部备忘录", "工作", "会议记录", "项目计划", "读书笔记", "旅行", "最近删除"]))
rows = "".join("<tr>" + "".join(f"<td style='border:1px solid #ddd;padding:4px 10px;text-align:right'>{(r * 7919 + c * 104729) % 99991 / 10:,.1f}</td>" for c in range(9)) + "</tr>" for r in range(1, 24))
menu = "".join("<hr style='border:0;border-top:1px solid #ccc;margin:5px 10px'>" if t == "-" else f"<div style='display:flex;justify-content:space-between;padding:4px 16px'><span>{t}</span><span style='color:#888'>{k}</span></div>" for t, k in [("新建备忘录", "⌘N"), ("新建文件夹", "⇧⌘N"), ("-", ""), ("打开…", "⌘O"), ("关闭", "⌘W"), ("存储", "⌘S"), ("导出为 PDF…", ""), ("-", ""), ("共享", "›"), ("锁定备忘录", ""), ("-", ""), ("打印…", "⌘P")])
top = "<div style='height:28px;background:rgba(245,245,247,.9);display:flex;gap:20px;align-items:center;padding:0 18px;" + FONT + "'><b></b><b>备忘录</b><span>文件</span><span>编辑</span><span>格式</span><span>显示</span><span>窗口</span><span>帮助</span></div>"
SPRITES = {
    # name: (width, height, page)
    "desk": (1920, 1200, f"<body style='margin:0;background:url({os.path.basename(pics['Mac Blue'])}) center/cover'>{top}"),
    "win": (980, 680, f"<body style='margin:0'><div style='{WINDOW}'>{BAR % '备忘录'}<div style='display:flex'><div style='width:170px;padding:10px;background:#f4f4f5;height:600px'>{sidebar}</div><div style='flex:1;padding:16px 24px'><h2 style='margin:0 0 10px'>周会记录</h2>{notes}</div></div></div>"),
    "win2": (1080, 740, f"<body style='margin:0'><div style='{WINDOW}'>{BAR % '季度预算.xlsx'}<table style='border-collapse:collapse;width:100%;font:13px Menlo'>{rows}</table></div>"),
    "menu": (330, 380, f"<body style='margin:0'><div style='{WINDOW};background:#f3f3f4;padding:6px 0;bottom:auto'>{menu}</div>"),
    "dialog": (560, 320, f"<body style='margin:0'><div style='{WINDOW};background:#f3f3f4;padding:22px 26px'><h3 style='margin:0 0 8px'>要存储对“周会记录”的更改吗？</h3><p>如果不存储，你所做的更改将会丢失。</p><div style='display:flex;gap:10px;justify-content:flex-end;margin-top:60px'><span style='padding:6px 18px;background:#fff;border-radius:7px'>不存储</span><span style='padding:6px 18px;background:#fff;border-radius:7px'>取消</span><span style='padding:6px 18px;background:#3b82f6;color:#fff;border-radius:7px'>存储</span></div></div>"),
    "bar": (1920, 90, f"<body style='margin:0;{FONT}'><div style='height:40px;background:#dfe1e5;display:flex;align-items:end;padding-left:90px'><div style='background:#fff;border-radius:9px 9px 0 0;padding:6px 60px 6px 16px'>旅行指南</div><div style='padding:6px 60px 6px 16px'>会话</div></div><div style='height:49px;background:#fff;border-bottom:1px solid #ddd;display:flex;align-items:center;padding-left:110px'><div style='width:760px;height:32px;background:#f1f3f4;border-radius:16px'></div></div>"),
    "site": (1920, 3000, f"<body style='margin:0;{FONT};background:#fff'><div style='padding:110px 60px 0'>" + "".join(
        f"<div style='display:flex;gap:28px;margin-bottom:34px;{'flex-direction:row-reverse' if i % 2 else ''}'><img src='{os.path.basename(p)}' style='width:760px;height:430px;object-fit:cover;border-radius:12px'><div style='flex:1'><h1 style='margin:0 0 12px'>第 {i + 1} 站</h1>{''.join('<p>' + html.escape(l) + '</p>' for l in readme[i * 4 % 20:i * 4 % 20 + 5])}</div></div>"
        for i, p in enumerate([pics["Big Sur Mountains"], os.path.join(ROOT, "docs/assets/readme/zh/session.png"), pics["Big Sur Coastline"], os.path.join(ROOT, "docs/assets/apps.jpg"), pics["Catalina Rock"], pics["Mac Blue"]])) + "</div>"),
}
for p in ["docs/assets/readme/zh/session.png", "docs/assets/apps.jpg"]:
    shutil.copy(os.path.join(ROOT, p), tmp)
for name, (w, h, body) in SPRITES.items():
    shot(os.path.join(OUT, name + ".png"), page(name, "<meta charset=utf-8>" + body), w, h, clear=True)
    print(name, os.path.getsize(os.path.join(OUT, name + ".png")) // 1024, "KB png")
# A terminal: what was there, what a command says, and a log that runs by.
sums = [l.split() for l in open(os.path.join(ROOT, "go.sum"), encoding="utf-8") if "/go.mod" not in l]
listing = [f"-rw-r--r--  1 dev  staff  {len(open(os.path.join(ROOT, 'internal/screen', f), 'rb').read()):6d} Dec 12 10:{i % 60:02d} {f}" for i, f in enumerate(sorted(f for f in os.listdir(os.path.join(ROOT, "internal/screen")) if f.endswith(".go")))][:26]
listing += ["--- PASS: TestAssembler (0.0%ds)" % (i % 10) for i in range(26 - len(listing))]
answer = [f"=== RUN   {n}" for n in ["TestConnect", "TestKeyframe", "TestSlowTurn", "TestInput", "TestPointer", "TestClipboard"]] + [f"--- PASS: {n} (0.{k}s)" for n, k in [("TestConnect", 31), ("TestKeyframe", 12), ("TestSlowTurn", 84), ("TestInput", 7), ("TestPointer", 5), ("TestClipboard", 9)]]
json.dump({"before": listing, "typed": "go test -v ./internal/screen", "answer": answer, "log": [f"go: downloading {m} {v}  {h[3:27]}" for m, v, h in sums[:80]]}, open(os.path.join(OUT, "shell.json"), "w"))

for name, (src, height) in SCENES.items():
    out = os.path.join(OUT, name + ".png")
    with tempfile.TemporaryDirectory() as profile:
        subprocess.run([CHROME, "--headless=new", "--disable-gpu", "--hide-scrollbars", "--no-first-run", f"--user-data-dir={profile}",
                        "--force-device-scale-factor=1.11111112", f"--window-size=1728,{height}", "--virtual-time-budget=3000",
                        f"--screenshot={out}", "file://" + src], check=True, stderr=subprocess.DEVNULL, stdout=subprocess.DEVNULL, timeout=60)
    # The page's words and boxes, for the text scheme: what an app's accessibility tree or a browser's page could give.
    runs = os.path.join(tmp, name + ".runs.html")
    open(runs, "w", encoding="utf-8").write(open(src, encoding="utf-8").read() + "<script>" + RUNS + "</script>")
    with tempfile.TemporaryDirectory() as profile:
        dom = subprocess.run([CHROME, "--headless=new", "--disable-gpu", "--hide-scrollbars", "--no-first-run", f"--user-data-dir={profile}",
                              f"--window-size=1728,{height}", "--virtual-time-budget=3000", "--dump-dom", "file://" + runs], check=True, stderr=subprocess.DEVNULL, stdout=subprocess.PIPE, timeout=60).stdout.decode()
    data = json.loads(html.unescape(dom.rsplit("RUNS[[", 1)[1].split("]]RUNS", 1)[0]))
    data["t"] = [r for r in data["t"] if name != "long" or r[1] < 1080]
    json.dump(data, open(os.path.join(OUT, name + ".json"), "w", encoding="utf-8"), ensure_ascii=False, separators=(",", ":"))
    print(name, len(data["t"]), "runs", os.path.getsize(out) // 1024, "KB png")
