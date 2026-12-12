package io.hermesh.lab3;

import android.os.Process;
import java.io.File;
import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.concurrent.atomic.AtomicInteger;

// N7: the same made-up streams read four ways.
public final class Ffi {
    static native void start(int n, int perSec, int size, int mode);
    static native void stop();
    static native int goroutines();
    static native int next(int id, byte[] out);
    static native int tryNext(int id, byte[] out);
    static native long nextAny(byte[] out);

    static final long[] lat = new long[400000];
    static final AtomicInteger count = new AtomicInteger();

    static void record(byte[] b) {
        long made = ByteBuffer.wrap(b, 0, 8).order(ByteOrder.LITTLE_ENDIAN).getLong();
        int i = count.getAndIncrement();
        if (i < lat.length) lat[i] = System.nanoTime() - made;
    }
    static void onFrame(int id, byte[] b) { record(b); } // from a Go thread

    static int threads() throws Exception {
        for (String l : Files.readAllLines(new File("/proc/self/status").toPath())) if (l.startsWith("Threads:")) return Integer.parseInt(l.substring(8).trim());
        return -1;
    }

    static String run(String how, int n, int perSec, int size, int secs) throws Exception {
        count.set(0);
        int threads0 = threads(), go0 = goroutines();
        long cpu0 = Process.getElapsedCpuTime();
        List<Thread> readers = new ArrayList<>();
        volatileStop = false;
        switch (how) {
            case "thread":
                start(n, perSec, size, 0);
                for (int k = 0; k < n; k++) { final int id = k; readers.add(new Thread(() -> { byte[] b = new byte[size]; while (next(id, b) > 0) record(b); })); }
                break;
            case "callback": start(n, perSec, size, 1); break;
            case "any":
                start(n, perSec, size, 2);
                readers.add(new Thread(() -> { byte[] b = new byte[size]; while ((int) nextAny(b) > 0) record(b); }));
                break;
            default: { // poll<ms>
                final int every = Integer.parseInt(how.substring(4));
                start(n, perSec, size, 0);
                readers.add(new Thread(() -> {
                    byte[] b = new byte[size];
                    while (!volatileStop) {
                        for (int id = 0; id < n; id++) while (tryNext(id, b) > 0) record(b);
                        try { Thread.sleep(every); } catch (InterruptedException e) { return; }
                    }
                }));
            }
        }
        for (Thread t : readers) t.start();
        Thread.sleep(secs * 1000L);
        int during = threads();
        long cpu = Process.getElapsedCpuTime() - cpu0;
        long t0 = System.nanoTime();
        volatileStop = true;
        stop();
        for (Thread t : readers) t.join(3000);
        long stopMs = (System.nanoTime() - t0) / 1000000;
        int alive = 0; for (Thread t : readers) if (t.isAlive()) alive++;
        Thread.sleep(500);
        int c = Math.min(count.get(), lat.length);
        long[] s = Arrays.copyOf(lat, c); Arrays.sort(s);
        return String.format("FFI how=%s n=%d rate=%d/s frames=%d of %d  late_us p50=%d p95=%d p99=%d max=%d  cpu_ms_per_s=%.1f  threads %d->%d->%d readers_left=%d goroutines %d->%d stop_ms=%d",
            how, n, perSec, c, n * perSec * secs, c == 0 ? -1 : s[c / 2] / 1000, c == 0 ? -1 : s[(int) (c * 0.95)] / 1000, c == 0 ? -1 : s[(int) (c * 0.99)] / 1000, c == 0 ? -1 : s[c - 1] / 1000,
            cpu / (double) secs, threads0, during, threads(), alive, go0, goroutines(), stopMs);
    }
    static volatile boolean volatileStop;
}
