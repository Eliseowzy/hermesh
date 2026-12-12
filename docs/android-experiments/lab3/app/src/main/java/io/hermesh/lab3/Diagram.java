package io.hermesh.lab3;

import android.app.Activity;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.graphics.pdf.PdfDocument;
import android.graphics.pdf.PdfRenderer;
import android.os.Handler;
import android.os.Looper;
import android.os.ParcelFileDescriptor;
import android.print.PdfPrint;
import android.print.PrintAttributes;
import android.view.View;
import android.view.ViewGroup;
import android.webkit.RenderProcessGoneDetail;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;

import org.json.JSONObject;

import java.io.File;
import java.io.FileOutputStream;

// R4: the shared Mermaid page in a WebView; the picture taken as a bitmap (WebView.draw) and as a PDF
// (PdfDocument canvas, and the print adapter), and what happens when the render process goes.
final class Diagram {
    static final String[][] SOURCES = {
        {"flow", "flowchart TD\n  A[手机 App] -->|签名请求| B(内核)\n  B --> C{已配对?}\n  C -->|是| D[经 relay 连到机器]\n  C -->|否| E[显示配对码]\n  D --> F[(本地存储)]\n  E --> A"},
        {"seq", "sequenceDiagram\n  participant P as 手机\n  participant R as Relay\n  participant M as Mac\n  P->>R: 请求加入 (RequestJoin)\n  R->>M: 转发\n  M-->>R: 批准\n  R-->>P: 证书\n  Note over P,M: 之后端到端加密"},
        {"big", big()},
    };
    static String big() { StringBuilder sb = new StringBuilder("flowchart LR\n"); for (int i = 0; i < 40; i++) sb.append("  n").append(i).append("[节点 ").append(i).append(" step] --> n").append((i * 7 + 3) % 40).append("\n"); return sb.toString(); }

    final Activity a; final Handler h = new Handler(Looper.getMainLooper()); final FrameLayout holder; WebView web; long t0; final float density; final File dir;
    Diagram(Activity a) { this.a = a; density = a.getResources().getDisplayMetrics().density; dir = a.getExternalFilesDir(null); holder = new FrameLayout(a); a.addContentView(holder, new ViewGroup.LayoutParams(-1, -1)); }

    void newWeb(Runnable ready) {
        t0 = System.nanoTime();
        web = new WebView(a);
        web.getSettings().setJavaScriptEnabled(true);
        web.getSettings().setAllowFileAccess(false); web.getSettings().setAllowContentAccess(false); web.getSettings().setBlockNetworkLoads(true);
        web.setVisibility(View.INVISIBLE);
        holder.addView(web, new FrameLayout.LayoutParams(1000, 1000));
        web.setWebViewClient(new WebViewClient() {
            @Override public WebResourceResponse shouldInterceptRequest(WebView v, WebResourceRequest r) {
                String p = r.getUrl().getPath();
                try { return new WebResourceResponse(p.endsWith(".js") ? "text/javascript" : "text/html", "utf-8", a.getAssets().open("diagram" + p)); }
                catch (Exception e) { return new WebResourceResponse("text/plain", "utf-8", 404, "Not Found", null, null); }
            }
            @Override public void onPageFinished(WebView v, String url) { MainActivity.log("DIAGRAM page loaded ms=" + (System.nanoTime() - t0) / 1000000); ready.run(); }
            @Override public boolean onRenderProcessGone(WebView v, RenderProcessGoneDetail d) {
                MainActivity.log("DIAGRAM render process gone crashed=" + d.didCrash());
                holder.removeView(v); v.destroy(); web = null;
                if (gone != null) { Runnable g = gone; gone = null; g.run(); }
                return true;
            }
        });
        web.loadUrl("https://diagram.invalid/index.html");
    }
    Runnable gone;

    interface Size { void got(int w, int h, long jsMs); }
    void draw(String source, Size then) {
        long s = System.nanoTime();
        web.evaluateJavascript("window.__r=null; draw(" + JSONObject.quote(source) + ", false).then(r => window.__r = JSON.stringify(r)).catch(e => window.__r = JSON.stringify({error: String(e)})); 1", x -> poll(s, then));
    }
    void poll(long s, Size then) {
        web.evaluateJavascript("window.__r", r -> {
            if (r == null || r.equals("null")) { h.postDelayed(() -> poll(s, then), 5); return; }
            try {
                JSONObject o = new JSONObject(new org.json.JSONTokener(r).nextValue().toString());
                if (o.has("error")) { MainActivity.log("DIAGRAM draw error " + o.getString("error")); return; }
                int w = o.getInt("width"), hh = o.getInt("height");
                long js = (System.nanoTime() - s) / 1000000;
                web.setLayoutParams(new FrameLayout.LayoutParams((int) Math.ceil(w * density), (int) Math.ceil(hh * density)));
                // Two frames for the new size to be laid out and painted.
                web.postVisualStateCallback(1, new WebView.VisualStateCallback() { @Override public void onComplete(long id) { h.postDelayed(() -> then.got(w, hh, js), 50); } });
            } catch (Exception e) { MainActivity.log("DIAGRAM bad answer " + r + " " + e); }
        });
    }

    Bitmap bitmap(int w, int hh, float zoom) {
        Bitmap b = Bitmap.createBitmap((int) (w * density * zoom), (int) (hh * density * zoom), Bitmap.Config.ARGB_8888);
        Canvas c = new Canvas(b); c.scale(zoom, zoom); web.draw(c); return b;
    }
    static void save(Bitmap b, File f) throws Exception { try (FileOutputStream o = new FileOutputStream(f)) { b.compress(Bitmap.CompressFormat.PNG, 100, o); } }
    static boolean blank(Bitmap b) { int first = b.getPixel(0, 0); for (int y = 0; y < b.getHeight(); y += 7) for (int x = 0; x < b.getWidth(); x += 7) if (b.getPixel(x, y) != first) return false; return true; }

    void run(int idx, Runnable done) {
        if (idx >= SOURCES.length) { done.run(); return; }
        String name = SOURCES[idx][0];
        draw(SOURCES[idx][1], (w, hh, js) -> {
            try {
                long t = System.nanoTime(); Bitmap b1 = bitmap(w, hh, 1); long ms1 = (System.nanoTime() - t) / 1000000;
                t = System.nanoTime(); Bitmap b4 = bitmap(w, hh, 4); long ms4 = (System.nanoTime() - t) / 1000000;
                save(b1, new File(dir, name + "-1x.png")); save(b4, new File(dir, name + "-4x.png"));
                // A PDF from the same draw call, on a PdfDocument page.
                t = System.nanoTime();
                PdfDocument doc = new PdfDocument();
                PdfDocument.Page page = doc.startPage(new PdfDocument.PageInfo.Builder(w, hh, 1).create());
                page.getCanvas().scale(1 / density, 1 / density); web.draw(page.getCanvas()); doc.finishPage(page);
                File pdf = new File(dir, name + "-canvas.pdf"); try (FileOutputStream o = new FileOutputStream(pdf)) { doc.writeTo(o); } doc.close();
                long msPdf = (System.nanoTime() - t) / 1000000;
                t = System.nanoTime();
                Bitmap fromPdf = raster(pdf, 4); long msRaster = (System.nanoTime() - t) / 1000000; save(fromPdf, new File(dir, name + "-canvaspdf-4x.png"));
                MainActivity.log(String.format("DIAGRAM %s size=%dx%d css px, js_ms=%d bitmap1x_ms=%d (%dx%d blank=%b) bitmap4x_ms=%d (%dx%d, %d MB) canvas_pdf_ms=%d (%d bytes) pdf_raster4x_ms=%d",
                    name, w, hh, js, ms1, b1.getWidth(), b1.getHeight(), blank(b1), ms4, b4.getWidth(), b4.getHeight(), b4.getByteCount() >> 20, msPdf, pdf.length(), msRaster));
                // The print adapter's PDF.
                long tp = System.nanoTime();
                File ppdf = new File(dir, name + "-print.pdf");
                PrintAttributes attrs = new PrintAttributes.Builder().setMediaSize(new PrintAttributes.MediaSize("d", "d", (int) Math.ceil(w / 96.0 * 1000) + 1, (int) Math.ceil(hh / 96.0 * 1000) + 1))
                    .setResolution(new PrintAttributes.Resolution("r", "r", 300, 300)).setMinMargins(PrintAttributes.Margins.NO_MARGINS).build();
                PdfPrint.print(web.createPrintDocumentAdapter(name), attrs, ParcelFileDescriptor.open(ppdf, ParcelFileDescriptor.MODE_CREATE | ParcelFileDescriptor.MODE_TRUNCATE | ParcelFileDescriptor.MODE_READ_WRITE), (ok, why) -> {
                    try {
                        long msPrint = (System.nanoTime() - tp) / 1000000;
                        String pages = "?";
                        if (ok) { save(raster(ppdf, 4), new File(dir, name + "-printpdf-4x.png")); try (PdfRenderer r = new PdfRenderer(ParcelFileDescriptor.open(ppdf, ParcelFileDescriptor.MODE_READ_ONLY))) { pages = r.getPageCount() + ""; } }
                        MainActivity.log("DIAGRAM " + name + " print_pdf ok=" + ok + " why=" + why + " ms=" + msPrint + " bytes=" + ppdf.length() + " pages=" + pages);
                    } catch (Exception e) { MainActivity.log("DIAGRAM print error " + e); }
                    run(idx + 1, done);
                });
            } catch (Exception e) { MainActivity.log("DIAGRAM error " + e); }
        });
    }
    static Bitmap raster(File pdf, float zoom) throws Exception {
        try (PdfRenderer r = new PdfRenderer(ParcelFileDescriptor.open(pdf, ParcelFileDescriptor.MODE_READ_ONLY)); PdfRenderer.Page p = r.openPage(0)) {
            Bitmap b = Bitmap.createBitmap((int) (p.getWidth() * zoom), (int) (p.getHeight() * zoom), Bitmap.Config.ARGB_8888);
            b.eraseColor(0xffffffff);
            p.render(b, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY); return b;
        }
    }

    void start() {
        WebView.enableSlowWholeDocumentDraw();
        newWeb(() -> run(0, () -> {
            MainActivity.log("DIAGRAM pictures done; ending the render process");
            long t = System.nanoTime();
            gone = () -> newWeb(() -> draw(SOURCES[0][1], (w, hh, js) -> {
                Bitmap b = bitmap(w, hh, 1);
                MainActivity.log("DIAGRAM recovered after render process gone: ms=" + (System.nanoTime() - t) / 1000000 + " blank=" + blank(b));
                MainActivity.log("DID diagram");
            }));
            boolean asked = web.getWebViewRenderProcess() != null && web.getWebViewRenderProcess().terminate();
            MainActivity.log("DIAGRAM terminate asked=" + asked);
        }));
    }
}
