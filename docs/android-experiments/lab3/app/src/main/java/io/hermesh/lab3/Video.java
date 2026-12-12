package io.hermesh.lab3;

import android.app.Activity;
import android.graphics.SurfaceTexture;
import android.media.MediaCodec;
import android.media.MediaFormat;
import android.os.Handler;
import android.os.HandlerThread;
import android.view.Surface;
import android.view.SurfaceHolder;
import android.view.SurfaceView;
import android.view.TextureView;
import android.view.ViewGroup;
import android.widget.FrameLayout;

import java.io.File;
import java.nio.file.Files;
import java.util.ArrayDeque;
import java.util.Arrays;
import java.util.List;

// R8: the H.264 stream the core delivered (Annex B, a frame per message), decoded with MediaCodec in its
// asynchronous mode, onto a SurfaceView or a TextureView. Frames are fed at the pace they arrived.
final class Video {
    static void run(Activity a, String view, boolean lowLatency, Runnable done) throws Exception {
        byte[] all = Files.readAllBytes(new File(a.getFilesDir(), "screen.h264").toPath());
        List<String> lines = Files.readAllLines(new File(a.getFilesDir(), "screen-frames.txt").toPath());
        int n = lines.size(); int[] at = new int[n], size = new int[n], off = new int[n]; int o = 0;
        for (int i = 0; i < n; i++) { String[] p = lines.get(i).split(" "); at[i] = Integer.parseInt(p[0]); size[i] = Integer.parseInt(p[1]); off[i] = o; o += size[i]; }
        FrameLayout holder = new FrameLayout(a);
        a.runOnUiThread(() -> {
            a.addContentView(holder, new ViewGroup.LayoutParams(-1, -1));
            if (view.equals("surface")) {
                SurfaceView sv = new SurfaceView(a); holder.addView(sv);
                sv.getHolder().addCallback(new SurfaceHolder.Callback() {
                    @Override public void surfaceCreated(SurfaceHolder h) { go(a, h.getSurface(), view, lowLatency, all, at, size, off, holder, done); }
                    @Override public void surfaceChanged(SurfaceHolder h, int f, int w, int hh) { }
                    @Override public void surfaceDestroyed(SurfaceHolder h) { }
                });
            } else {
                TextureView tv = new TextureView(a); holder.addView(tv);
                tv.setSurfaceTextureListener(new TextureView.SurfaceTextureListener() {
                    @Override public void onSurfaceTextureAvailable(SurfaceTexture s, int w, int h) { go(a, new Surface(s), view, lowLatency, all, at, size, off, holder, done); }
                    @Override public void onSurfaceTextureSizeChanged(SurfaceTexture s, int w, int h) { }
                    @Override public boolean onSurfaceTextureDestroyed(SurfaceTexture s) { return true; }
                    @Override public void onSurfaceTextureUpdated(SurfaceTexture s) { }
                });
            }
        });
    }

    static void go(Activity a, Surface surface, String view, boolean lowLatency, byte[] all, int[] at, int[] size, int[] off, FrameLayout holder, Runnable done) {
        try {
            int n = at.length;
            long[] queued = new long[n], decoded = new long[n], rendered = new long[n];
            MediaFormat f = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, 1280, 720);
            if (lowLatency) f.setInteger(MediaFormat.KEY_LOW_LATENCY, 1);
            MediaCodec codec = MediaCodec.createDecoderByType(MediaFormat.MIMETYPE_VIDEO_AVC);
            HandlerThread ht = new HandlerThread("codec"); ht.start(); Handler h = new Handler(ht.getLooper());
            ArrayDeque<Integer> free = new ArrayDeque<>();
            int[] fed = {0}, out = {0}; long start = System.nanoTime(); String[] fmt = {""};
            Runnable[] feed = new Runnable[1];
            feed[0] = () -> {
                while (fed[0] < n && !free.isEmpty()) {
                    long due = start + at[fed[0]] * 1000000L - at[0] * 1000000L;
                    long wait = (due - System.nanoTime()) / 1000000;
                    if (wait > 0) { h.postDelayed(feed[0], wait); return; }
                    int idx = free.poll(), i = fed[0]++;
                    codec.getInputBuffer(idx).put(all, off[i], size[i]);
                    queued[i] = System.nanoTime();
                    codec.queueInputBuffer(idx, 0, size[i], i, 0); // the frame's number as its time
                }
            };
            codec.setCallback(new MediaCodec.Callback() {
                @Override public void onInputBufferAvailable(MediaCodec c, int idx) { free.add(idx); feed[0].run(); }
                @Override public void onOutputBufferAvailable(MediaCodec c, int idx, MediaCodec.BufferInfo info) {
                    int i = (int) info.presentationTimeUs; if (i >= 0 && i < n) decoded[i] = System.nanoTime();
                    c.releaseOutputBuffer(idx, true); out[0]++;
                    if (out[0] == n) h.postDelayed(() -> finish(a, codec, ht, view, lowLatency, fmt[0], n, queued, decoded, rendered, holder, done), 300);
                }
                @Override public void onError(MediaCodec c, MediaCodec.CodecException e) { MainActivity.log("VIDEO error " + e.getDiagnosticInfo()); }
                @Override public void onOutputFormatChanged(MediaCodec c, MediaFormat nf) { fmt[0] = nf.getInteger(MediaFormat.KEY_WIDTH) + "x" + nf.getInteger(MediaFormat.KEY_HEIGHT); }
            }, h);
            codec.setOnFrameRenderedListener((c, ptsUs, nanoTime) -> { int i = (int) ptsUs; if (i >= 0 && i < n) rendered[i] = System.nanoTime(); }, h);
            codec.configure(f, surface, null, 0);
            codec.start();
            h.postDelayed(() -> { if (out[0] < n) finish(a, codec, ht, view, lowLatency, fmt[0], n, queued, decoded, rendered, holder, done); }, (at[n - 1] - at[0]) + 5000);
        } catch (Exception e) { MainActivity.log("VIDEO failed " + e); }
    }

    static boolean finished;
    static void finish(Activity a, MediaCodec codec, HandlerThread ht, String view, boolean lowLatency, String fmt, int n, long[] queued, long[] decoded, long[] rendered, FrameLayout holder, Runnable done) {
        if (finished) return; finished = true;
        long[] d = new long[n], r = new long[n]; int nd = 0, nr = 0;
        for (int i = 0; i < n; i++) { if (decoded[i] != 0) d[nd++] = decoded[i] - queued[i]; if (rendered[i] != 0) r[nr++] = rendered[i] - queued[i]; }
        d = Arrays.copyOf(d, nd); r = Arrays.copyOf(r, nr); Arrays.sort(d); Arrays.sort(r);
        MainActivity.log(String.format("VIDEO view=%s low_latency=%b codec=%s picture=%s frames=%d decoded=%d rendered_reported=%d  queue->decoded ms p50=%.1f p95=%.1f max=%.1f  queue->rendered ms p50=%.1f p95=%.1f",
            view, lowLatency, codec.getName(), fmt, n, nd, nr, nd == 0 ? -1 : d[nd / 2] / 1e6, nd == 0 ? -1 : d[(int) (nd * 0.95)] / 1e6, nd == 0 ? -1 : d[nd - 1] / 1e6, nr == 0 ? -1 : r[nr / 2] / 1e6, nr == 0 ? -1 : r[(int) (nr * 0.95)] / 1e6));
        codec.stop(); codec.release(); ht.quitSafely();
        a.runOnUiThread(() -> { ((ViewGroup) holder.getParent()).removeView(holder); finished = false; done.run(); });
    }
}
