package io.hermesh.renderlab;

import android.app.Activity;
import android.os.Bundle;
import android.util.Log;
import android.webkit.JavascriptInterface;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.TextView;
import androidx.javascriptengine.JavaScriptIsolate;
import androidx.javascriptengine.JavaScriptSandbox;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import org.json.JSONObject;

/** Runs the iOS highlighter bundle in the engines an Android app can use, and writes the same result lines as on the Mac. */
public final class MainActivity extends Activity {
    private TextView text;
    private void say(String s) { Log.i("RENDERLAB", s); runOnUiThread(() -> text.append(s + "\n")); }
    private String asset(String path) throws Exception { try (InputStream in = getAssets().open(path)) { ByteArrayOutputStream o = new ByteArrayOutputStream(); byte[] b = new byte[65536]; int n; while ((n = in.read(b)) > 0) o.write(b, 0, n); return o.toString("UTF-8"); } }
    private void save(String name, String body) throws Exception { File f = new File(getExternalFilesDir(null), name); try (FileOutputStream o = new FileOutputStream(f)) { o.write(body.getBytes(StandardCharsets.UTF_8)); } say("wrote " + f + " (" + body.length() + ")"); }

    final class Bridge {
        final StringBuilder out = new StringBuilder(); final CountDownLatch done = new CountDownLatch(1);
        @JavascriptInterface public String readFile(String p) { try { return asset(p); } catch (Exception e) { return null; } }
        @JavascriptInterface public void print(String s) { out.append(s).append('\n'); }
        @JavascriptInterface public void finish() { done.countDown(); }
    }

    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        text = new TextView(this); setContentView(text);
        String variants = getIntent().getStringExtra("variants"); String script = getIntent().getStringExtra("script"); String engines = getIntent().getStringExtra("engines");
        final String[] vs = (variants == null ? "ES2024,ES2018,auto" : variants).split(","); final String sc = script == null ? "run.js" : script; final String en = engines == null ? "webview,sandbox" : engines;
        new Thread(() -> { try { for (String v : vs) { if (en.contains("webview")) webview(v, sc); if (en.contains("sandbox")) sandbox(v, sc); } } catch (Throwable t) { say("FATAL " + Log.getStackTraceString(t)); } say("RENDERLAB_DONE"); }).start();
    }

    private void webview(String variant, String script) throws Exception {
        final Bridge br = new Bridge(); final WebView[] w = new WebView[1]; final String[] ua = new String[1]; CountDownLatch ready = new CountDownLatch(1);
        String boot = "(function(){try{globalThis.ROOT='hl';globalThis.readFile=function(p){return Host.readFile(p)};globalThis.print=function(s){Host.print(String(s))};globalThis.readLanguage=function(id){return Host.readFile('hl/langs/'+id+'.json')};"
            + "(0,eval)(Host.readFile('hl/variants/" + variant + ".js'));(0,eval)(Host.readFile('hl/" + script + "'));}catch(e){Host.print('#fatal '+e+' '+(e&&e.stack))}Host.finish();})()";
        runOnUiThread(() -> { w[0] = new WebView(this); w[0].getSettings().setJavaScriptEnabled(true); w[0].getSettings().setBlockNetworkLoads(true); ua[0] = w[0].getSettings().getUserAgentString(); w[0].addJavascriptInterface(br, "Host");
            w[0].setWebViewClient(new WebViewClient() { @Override public void onPageFinished(WebView v, String url) { ready.countDown(); } }); w[0].loadDataWithBaseURL("https://renderlab.invalid/", "<html><body></body></html>", "text/html", "utf-8", null); });
        ready.await(30, TimeUnit.SECONDS); long t = System.currentTimeMillis();
        runOnUiThread(() -> w[0].evaluateJavascript(boot, null));
        boolean ok = br.done.await(15, TimeUnit.MINUTES);
        say("webview " + variant + " " + script + " finished=" + ok + " wall_ms=" + (System.currentTimeMillis() - t) + " ua=" + ua[0]);
        save("webview-" + variant + "-" + script + ".txt", "#ua " + ua[0] + "\n" + br.out);
        runOnUiThread(() -> w[0].destroy());
    }

    private void sandbox(String variant, String script) throws Exception {
        if (!JavaScriptSandbox.isSupported()) { say("sandbox: not supported by this WebView"); return; }
        long t = System.currentTimeMillis();
        JavaScriptSandbox sb = JavaScriptSandbox.createConnectedInstanceAsync(getApplicationContext()).get(30, TimeUnit.SECONDS);
        try (JavaScriptIsolate iso = sb.createIsolate()) {
            iso.evaluateJavaScriptAsync("globalThis.__F={};globalThis.__O=[];globalThis.ROOT='hl';globalThis.readFile=function(p){return __F[p]};globalThis.print=function(s){__O.push(String(s))};globalThis.readLanguage=function(id){return __F['hl/langs/'+id+'.json']};''").get(30, TimeUnit.SECONDS);
            String[] langs = getAssets().list("hl/langs"); int n = 0;
            for (String f : langs) { iso.evaluateJavaScriptAsync("__F[" + JSONObject.quote("hl/langs/" + f) + "]=" + JSONObject.quote(asset("hl/langs/" + f)) + ";''").get(60, TimeUnit.SECONDS); n++; }
            for (String f : new String[] {"samples.json", "ids.json"}) iso.evaluateJavaScriptAsync("__F[" + JSONObject.quote("hl/" + f) + "]=" + JSONObject.quote(asset("hl/" + f)) + ";''").get(60, TimeUnit.SECONDS);
            long loaded = System.currentTimeMillis();
            iso.evaluateJavaScriptAsync(asset("hl/variants/" + variant + ".js") + ";globalThis.Highlighter=Highlighter;''").get(60, TimeUnit.SECONDS);
            String r; try { iso.evaluateJavaScriptAsync(asset("hl/" + script) + ";''").get(15, TimeUnit.MINUTES); } catch (Exception e) { say("sandbox run error " + e); }
            StringBuilder all = new StringBuilder(); int i = 0;
            while (true) { r = iso.evaluateJavaScriptAsync("__O.slice(" + i + "," + (i + 50) + ").join('\\n')").get(60, TimeUnit.SECONDS); if (r.isEmpty()) break; all.append(r).append('\n'); i += 50; }
            say("sandbox " + variant + " " + script + " files=" + n + " preload_ms=" + (loaded - t) + " wall_ms=" + (System.currentTimeMillis() - t));
            save("sandbox-" + variant + "-" + script + ".txt", all.toString());
        } finally { sb.close(); }
    }
}
