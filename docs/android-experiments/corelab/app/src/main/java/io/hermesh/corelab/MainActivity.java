package io.hermesh.corelab;

import android.app.Activity;
import android.content.Intent;
import android.os.Bundle;
import android.os.Debug;
import android.os.SystemClock;
import android.widget.TextView;

import java.io.File;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.List;

public class MainActivity extends Activity {
    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        TextView tv = new TextView(this); tv.setText("corelab"); setContentView(tv);
        handle(getIntent());
    }
    @Override protected void onNewIntent(Intent i) { super.onNewIntent(i); handle(i); }

    static final android.os.Handler main = new android.os.Handler(android.os.Looper.getMainLooper());
    static boolean paused;
    static int graceMs = 15000;
    static final Runnable pauseNow = () -> { Core.pause(); paused = true; App.log("LIFE called pause"); };

    @Override protected void onStart() {
        super.onStart();
        App.log("LIFE start lifecycle=" + App.lifecycle);
        main.removeCallbacks(pauseNow);
        if (App.started && paused) { Core.resume(); paused = false; App.log("LIFE called resume"); }
    }
    @Override protected void onStop() {
        super.onStop();
        App.log("LIFE stop lifecycle=" + App.lifecycle);
        if (!App.started) return;
        if (App.lifecycle.equals("pause")) pauseNow.run();
        if (App.lifecycle.equals("grace")) main.postDelayed(pauseNow, graceMs);
    }

    void handle(Intent i) {
        if (i.getStringExtra("hook") != null) App.hook = i.getStringExtra("hook");
        if (i.getStringExtra("lifecycle") != null) App.lifecycle = i.getStringExtra("lifecycle");
        graceMs = i.getIntExtra("grace_ms", graceMs);
        String cmd = i.getStringExtra("cmd");
        if (cmd == null) return;
        new Thread(() -> run(cmd, i), "cmd").start();
    }

    void run(String cmd, Intent i) {
        try {
            switch (cmd) {
                case "pause": Core.pause(); break;
                case "resume": Core.resume(); break;
                case "network": Core.networkChanged(); break;
                case "path": Core.pathChanged(); break;
                case "stats": stats(); break;
                case "loop": loop(); break;
                case "streams": streams(i.getIntExtra("n", 1), i.getIntExtra("secs", 10)); break;
                case "unary": {
                    String m = i.getStringExtra("method");
                    int n = i.getIntExtra("n", 1);
                    long[] ns = new long[n];
                    int len = 0;
                    for (int k = 0; k < n; k++) { long t = System.nanoTime(); len = Core.unary(m, new byte[0], 5000).length; ns[k] = System.nanoTime() - t; }
                    java.util.Arrays.sort(ns);
                    App.log("UNARY " + m + " n=" + n + " bytes=" + len + " p50_us=" + ns[n / 2] / 1000 + " p95_us=" + ns[(int) (n * 0.95)] / 1000);
                    break;
                }
            }
            App.log("DID " + cmd);
        } catch (Throwable e) { App.log("ERR " + cmd + " " + e); }
    }

    // Opens n Watch streams through the real FFI, each read by its own blocking thread, and closes them after secs.
    void streams(int n, int secs) throws Exception {
        int before = threads();
        long[] ids = new long[n];
        int[] frames = new int[n];
        List<Thread> ts = new ArrayList<>();
        for (int k = 0; k < n; k++) {
            final int idx = k;
            ids[k] = Core.streamOpen("Watch", new byte[0]);
            Thread t = new Thread(() -> {
                try { while (Core.streamNext(ids[idx]) != null) frames[idx]++; }
                catch (RuntimeException e) { App.log("STREAM " + idx + " ended: " + e.getMessage()); }
            }, "stream-" + k);
            t.start(); ts.add(t);
        }
        Thread.sleep(secs * 1000L);
        int during = threads();
        long t0 = System.nanoTime();
        for (long id : ids) Core.streamClose(id);
        for (Thread t : ts) t.join(5000);
        long closeMs = (System.nanoTime() - t0) / 1000000;
        int alive = 0; for (Thread t : ts) if (t.isAlive()) alive++;
        int total = 0; for (int f : frames) total += f;
        Thread.sleep(1000);
        App.log("STREAMS n=" + n + " frames=" + total + " threads before=" + before + " during=" + during + " after=" + threads() + " readers_still_alive=" + alive + " close_ms=" + closeMs);
    }

    // Can this app reach the kernel's own loopback port in clear text? By a plain socket, and by the HTTP stack.
    void loop() throws Exception {
        org.json.JSONObject c = new org.json.JSONObject(App.core);
        int port = c.getInt("port"); String token = c.getString("token");
        for (boolean auth : new boolean[] {false, true}) {
            try (java.net.Socket s = new java.net.Socket("127.0.0.1", port)) {
                s.setSoTimeout(3000);
                String req = "GET /screen/none HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: Upgrade\r\nUpgrade: hermesh-screen\r\n" + (auth ? "Authorization: Bearer " + token + "\r\n" : "") + "\r\n";
                s.getOutputStream().write(req.getBytes());
                String line = new java.io.BufferedReader(new java.io.InputStreamReader(s.getInputStream())).readLine();
                App.log("LOOP plain socket, " + (auth ? "with" : "without") + " the token: " + line);
            } catch (Exception e) { App.log("LOOP plain socket failed: " + e); }
        }
        try {
            java.net.HttpURLConnection h = (java.net.HttpURLConnection) new java.net.URL("http://127.0.0.1:" + port + "/screen/none").openConnection();
            h.setRequestProperty("Authorization", "Bearer " + token);
            App.log("LOOP HttpURLConnection: status " + h.getResponseCode());
        } catch (Exception e) { App.log("LOOP HttpURLConnection failed: " + e.getClass().getSimpleName() + ": " + e.getMessage()); }
    }

    static int threads() throws Exception {
        for (String l : Files.readAllLines(new File("/proc/self/status").toPath())) if (l.startsWith("Threads:")) return Integer.parseInt(l.substring(8).trim());
        return -1;
    }

    void stats() throws Exception {
        Debug.MemoryInfo mi = new Debug.MemoryInfo(); Debug.getMemoryInfo(mi);
        App.log("STATS pss_kb=" + mi.getTotalPss() + " native_pss_kb=" + mi.nativePss + " threads=" + threads() + " uptime_ms=" + SystemClock.elapsedRealtime());
    }
}
