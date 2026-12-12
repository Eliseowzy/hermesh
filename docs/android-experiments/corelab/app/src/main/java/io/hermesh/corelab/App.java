package io.hermesh.corelab;

import android.app.Application;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.os.SystemClock;
import android.util.Log;

// The core lives with the process, as the plan has it: not with an Activity.
public class App extends Application {
    static final String TAG = "corelab";
    static volatile boolean started;
    static volatile String core = "{}";
    static volatile String hook = "none";       // none | callback: what a network change does
    static volatile String lifecycle = "none";  // none | pause: what leaving the front does
    static volatile Network current;

    static void log(String s) { Log.i(TAG, "T=" + System.currentTimeMillis() + " " + s); }

    @Override public void onCreate() {
        super.onCreate();
        new Thread(() -> {
            long t0 = SystemClock.elapsedRealtimeNanos();
            System.loadLibrary("hermeshcore");
            System.loadLibrary("corejni");
            long t1 = SystemClock.elapsedRealtimeNanos();
            String r = Core.start(getFilesDir() + "/core");
            long t2 = SystemClock.elapsedRealtimeNanos();
            core = r; started = true;
            log("CORE " + r + " load_ms=" + (t1 - t0) / 1e6 + " start_ms=" + (t2 - t1) / 1e6);
            try {
                long u0 = SystemClock.elapsedRealtimeNanos();
                byte[] st = Core.unary("GetStatus", new byte[0], 5000);
                log("UNARY GetStatus bytes=" + st.length + " ms=" + (SystemClock.elapsedRealtimeNanos() - u0) / 1e6);
            } catch (RuntimeException e) { log("UNARY error " + e.getMessage()); }
        }, "core-start").start();

        ConnectivityManager cm = getSystemService(ConnectivityManager.class);
        cm.registerDefaultNetworkCallback(new ConnectivityManager.NetworkCallback() {
            @Override public void onAvailable(Network n) {
                log("NET available " + n + " hook=" + hook);
                boolean changed = current != null && !n.equals(current);
                boolean back = current == null;
                current = n;
                if (started && hook.equals("callback") && (changed || back)) { Core.networkChanged(); log("NET called networkChanged"); }
            }
            @Override public void onLost(Network n) { log("NET lost " + n); if (n.equals(current)) current = null; }
            @Override public void onCapabilitiesChanged(Network n, NetworkCapabilities c) {
                boolean cell = c.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR);
                log("NET caps " + n + " cell=" + cell + " validated=" + c.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED));
                if (started && hook.equals("callback")) Core.setCellular(cell ? 1 : 0);
            }
            @Override public void onLinkPropertiesChanged(Network n, LinkProperties lp) {
                log("NET link " + n + " " + lp.getInterfaceName() + " " + lp.getLinkAddresses());
                if (started && hook.equals("callback")) { Core.pathChanged(); }
            }
        });
    }
}
