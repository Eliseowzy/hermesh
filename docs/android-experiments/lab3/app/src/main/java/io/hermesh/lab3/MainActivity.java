package io.hermesh.lab3;

import android.app.Activity;
import android.content.Intent;
import android.os.Bundle;
import android.util.Base64;
import android.util.Log;
import android.view.WindowManager;
import android.widget.TextView;

public class MainActivity extends Activity {
    static void log(String s) { Log.i("lab3", "T=" + System.currentTimeMillis() + " " + s); }

    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        TextView tv = new TextView(this); tv.setText("lab3"); setContentView(tv);
        handle(getIntent());
    }
    @Override protected void onNewIntent(Intent i) { super.onNewIntent(i); handle(i); }

    static String[] msgs(Intent i) {
        String m = i.getStringExtra("msgs");
        if (m != null) return m.split(",");
        int n = i.getIntExtra("n", 1);
        String[] out = new String[n];
        for (int k = 0; k < n; k++) out[k] = Base64.encodeToString(("hermesh-lab-" + k).getBytes(), Base64.NO_WRAP);
        return out;
    }

    void handle(Intent i) {
        String cmd = i.getStringExtra("cmd");
        if (cmd == null) return;
        String tag = i.getStringExtra("tag") == null ? "-" : i.getStringExtra("tag");
        if (cmd.equals("diagram")) { new Diagram(this).start(); return; }
        if (cmd.equals("video")) {
            String[] views = {"surface", "texture"}; boolean[] low = {true, false};
            Runnable[] next = new Runnable[1]; int[] k = {0};
            next[0] = () -> { int vi = k[0]++; if (vi >= 4) { log("DID video"); return; } try { Video.run(this, views[vi / 2], low[vi % 2], next[0]); } catch (Exception e) { log("VIDEO failed " + e); } };
            next[0].run(); return;
        }
        if (cmd.equals("ks_peruse")) { try { Keys.perUse(this); } catch (Exception e) { log("KS peruse failed " + e); } return; }
        if (cmd.equals("ks_auth")) { Keys.authThenSign(this, msgs(i), tag, i.getBooleanExtra("hold", false)); return; }
        new Thread(() -> {
            try {
                switch (cmd) {
                    case "ffi":
                        System.loadLibrary("ffilab"); System.loadLibrary("ffijni");
                        for (String c : i.getStringExtra("cases").split(";")) {
                            String[] p = c.split(",");
                            for (String how : i.getStringExtra("hows").split(",")) log(Ffi.run(how, Integer.parseInt(p[0]), Integer.parseInt(p[1]), 256, i.getIntExtra("secs", 10)));
                        }
                        break;
                    case "md": Md.run(); break;
                    case "ks_create": Keys.create(i.getIntExtra("auth_secs", 5)); break;
                    case "ks_sign": log("KS batch tag=" + tag + " all_signed=" + Keys.sign(msgs(i), tag)); break;
                }
                log("DID " + cmd + " tag=" + tag);
            } catch (Throwable e) { log("ERR " + cmd + " " + e); }
        }, "cmd").start();
    }
}
