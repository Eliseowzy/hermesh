package io.hermesh.mathlab;

import android.app.Activity;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.graphics.Color;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.util.Log;
import android.view.View;
import android.webkit.JavascriptInterface;
import android.webkit.WebView;
import com.agog.mathdisplay.MTMathView;
import com.agog.mathdisplay.parse.MTParseErrors;
import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import org.json.JSONArray;
import org.json.JSONObject;
import ru.noties.jlatexmath.JLatexMathDrawable;

/** Draws the same formulas with three candidates at 54 pixels to the em, black on white, one picture each. */
public final class MainActivity extends Activity {
    private JSONArray formulas;
    private final JSONObject results = new JSONObject();
    private WebView web;

    private void save(String name, Bitmap b) throws Exception { try (FileOutputStream o = new FileOutputStream(new File(getExternalFilesDir(null), name))) { b.compress(Bitmap.CompressFormat.PNG, 100, o); } }
    private void write(String name, String s) throws Exception { try (FileOutputStream o = new FileOutputStream(new File(getExternalFilesDir(null), name))) { o.write(s.getBytes(StandardCharsets.UTF_8)); } }

    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        WebView.enableSlowWholeDocumentDraw();
        try (InputStream in = getAssets().open("formulas.json")) { formulas = new JSONArray(new String(in.readAllBytes(), StandardCharsets.UTF_8)); } catch (Exception e) { throw new RuntimeException(e); }
        try { results.put("androidmath", androidMath()); results.put("jlatexmath", jlatexmath()); } catch (Exception e) { Log.i("MATHLAB", "FATAL " + Log.getStackTraceString(e)); }
        katex();
    }

    private JSONArray androidMath() throws Exception {
        JSONArray out = new JSONArray();
        for (int i = 0; i < formulas.length(); i++) {
            JSONObject f = formulas.getJSONObject(i), r = new JSONObject().put("i", i); long t = System.nanoTime();
            try {
                MTMathView v = new MTMathView(this, null, 0);
                v.setDisplayErrorInline(false); v.setFontSize(54f);
                v.setLabelMode(f.getBoolean("display") ? MTMathView.MTMathViewMode.KMTMathViewModeDisplay : MTMathView.MTMathViewMode.KMTMathViewModeText);
                v.setLatex(f.getString("tex"));
                if (v.getLastError().getErrorcode() != MTParseErrors.ErrorNone) { out.put(r.put("ok", false).put("err", String.valueOf(v.getLastError().getErrordesc()))); continue; }
                v.measure(View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED), View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED));
                int w = Math.max(1, v.getMeasuredWidth()), h = Math.max(1, v.getMeasuredHeight()); v.layout(0, 0, w, h);
                Bitmap bm = Bitmap.createBitmap(w, h, Bitmap.Config.ARGB_8888); Canvas c = new Canvas(bm); c.drawColor(Color.WHITE); v.draw(c);
                save("am-" + i + ".png", bm); out.put(r.put("ok", true).put("w", w).put("h", h).put("ms", (System.nanoTime() - t) / 1e6));
            } catch (Throwable e) { out.put(r.put("ok", false).put("err", String.valueOf(e))); }
        }
        return out;
    }

    private JSONArray jlatexmath() throws Exception {
        JSONArray out = new JSONArray();
        for (int i = 0; i < formulas.length(); i++) {
            JSONObject f = formulas.getJSONObject(i), r = new JSONObject().put("i", i); long t = System.nanoTime();
            try {
                JLatexMathDrawable d = JLatexMathDrawable.builder(f.getString("tex")).textSize(54f).padding(0).background(Color.WHITE).align(JLatexMathDrawable.ALIGN_LEFT).build();
                int w = Math.max(1, d.getIntrinsicWidth()), h = Math.max(1, d.getIntrinsicHeight()); d.setBounds(0, 0, w, h);
                Bitmap bm = Bitmap.createBitmap(w, h, Bitmap.Config.ARGB_8888); Canvas c = new Canvas(bm); c.drawColor(Color.WHITE); d.draw(c);
                save("jlm-" + i + ".png", bm); out.put(r.put("ok", true).put("w", w).put("h", h).put("ms", (System.nanoTime() - t) / 1e6));
            } catch (Throwable e) { out.put(r.put("ok", false).put("err", String.valueOf(e).replace('\n', ' '))); }
        }
        return out;
    }

    private void katex() {
        web = new WebView(this); web.getSettings().setJavaScriptEnabled(true); web.getSettings().setAllowFileAccess(true); setContentView(web);
        final long t = System.nanoTime();
        web.addJavascriptInterface(new Object() {
            @JavascriptInterface public String formulas() { return formulas.toString(); }
            @JavascriptInterface public void done(String rects, double height) { new Handler(Looper.getMainLooper()).postDelayed(() -> capture(rects, (int) Math.ceil(height), (System.nanoTime() - t) / 1e6), 500); }
        }, "Host");
        web.loadUrl("file:///android_asset/katex/page.html");
    }

    private void capture(String rects, int height, double ms) {
        try {
            int w = web.getWidth();
            web.measure(View.MeasureSpec.makeMeasureSpec(w, View.MeasureSpec.EXACTLY), View.MeasureSpec.makeMeasureSpec(height, View.MeasureSpec.EXACTLY)); web.layout(0, 0, w, height);
            Bitmap page = Bitmap.createBitmap(w, height, Bitmap.Config.ARGB_8888); Canvas c = new Canvas(page); c.drawColor(Color.WHITE); web.draw(c);
            JSONArray in = new JSONArray(rects), out = new JSONArray();
            for (int k = 0; k < in.length(); k++) {
                JSONObject r = in.getJSONObject(k);
                if (r.getBoolean("ok")) {
                    int x = Math.max(0, (int) Math.floor(r.getDouble("x")) - 2), y = Math.max(0, (int) Math.floor(r.getDouble("y")) - 6), cw = Math.min(w - x, (int) Math.ceil(r.getDouble("w")) + 4), ch = Math.min(height - y, (int) Math.ceil(r.getDouble("h")) + 12);
                    if (cw > 0 && ch > 0) save("katex-" + r.getInt("i") + ".png", Bitmap.createBitmap(page, x, y, cw, ch)); r.put("clipped", r.getDouble("x") + r.getDouble("w") > w);
                }
                out.put(r);
            }
            results.put("katex", out).put("katex_total_ms", ms).put("density", getResources().getDisplayMetrics().density);
            write("results.json", results.toString());
        } catch (Throwable e) { Log.i("MATHLAB", "FATAL " + Log.getStackTraceString(e)); }
        Log.i("MATHLAB", "MATHLAB_DONE");
    }
}
