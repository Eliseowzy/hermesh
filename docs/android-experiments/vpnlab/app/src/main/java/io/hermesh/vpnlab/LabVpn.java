package io.hermesh.vpnlab;

import android.content.Intent;
import android.net.VpnService;
import android.os.ParcelFileDescriptor;
import android.util.Log;

// A VPN that takes every IPv4 route and forwards nothing: what goes into it is lost.
public class LabVpn extends VpnService {
    static ParcelFileDescriptor tun;
    @Override public int onStartCommand(Intent i, int flags, int id) {
        try {
            String mode = i == null || i.getStringExtra("mode") == null ? "full" : i.getStringExtra("mode");
            if (tun != null) { tun.close(); tun = null; }
            if (mode.equals("off")) { stopSelf(); return START_NOT_STICKY; }
            Builder b = new Builder().setSession("vpnlab").addAddress("10.99.0.2", 32).addRoute("0.0.0.0", 0);
            if (mode.equals("bypass")) b.allowBypass();
            if (mode.equals("lan")) b.excludeRoute(new android.net.IpPrefix(java.net.InetAddress.getByName("10.0.2.0"), 24)); // "allow LAN access", API 33+
            tun = b.establish();
            Log.i("vpnlab", "VPN established mode=" + mode + " " + tun);
        } catch (Exception e) { Log.i("vpnlab", "VPN failed " + e); }
        return START_STICKY;
    }
    @Override public void onDestroy() { try { if (tun != null) tun.close(); } catch (Exception e) { } super.onDestroy(); }
}
