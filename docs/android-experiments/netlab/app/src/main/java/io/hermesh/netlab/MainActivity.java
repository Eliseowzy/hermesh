package io.hermesh.netlab;

import android.app.Activity;
import android.net.ConnectivityManager;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.os.Build;
import android.os.Bundle;
import android.util.Log;
import android.widget.ScrollView;
import android.widget.TextView;
import java.net.InetAddress;
import java.net.NetworkInterface;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import org.json.JSONArray;
import org.json.JSONObject;

public final class MainActivity extends Activity {
    private TextView text;
    private void out(String s) { Log.i("NETLAB", s); runOnUiThread(() -> text.append(s + "\n\n")); }
    private static String go(JSONObject arg) { return new String(Native.run(arg.toString().getBytes(StandardCharsets.UTF_8)), StandardCharsets.UTF_8); }

    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        text = new TextView(this); text.setTextIsSelectable(true); ScrollView sv = new ScrollView(this); sv.addView(text); setContentView(sv);
        String only = getIntent().getStringExtra("run");
        if ("relay".equals(only)) { relay(getIntent().getStringExtra("url")); return; }
        new Thread(() -> { try { run(only); } catch (Throwable t) { out("FATAL " + Log.getStackTraceString(t)); } out("NETLAB_DONE"); }).start();
    }

    private boolean freezing, stopped;
    @Override protected void onStop() { super.onStop(); if (freezing) { stopped = true; Log.i("NETLAB", "APP stop"); try { go(new JSONObject().put("probe", "app_pause")); } catch (Exception e) { } } }
    @Override protected void onStart() { super.onStart(); if (freezing && stopped) { stopped = false; Log.i("NETLAB", "APP start"); try { go(new JSONObject().put("probe", "app_resume")); } catch (Exception e) { } } }
    @Override protected void onNewIntent(android.content.Intent i) { super.onNewIntent(i); }

    // The recovery experiment: the Go side keeps three relay connections; this tells it what the system says.
    private void relay(String url) {
        getWindow().addFlags(android.view.WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        ConnectivityManager cm = getSystemService(ConnectivityManager.class);
        String freeze = getIntent().getStringExtra("freeze");
        if (freeze != null) { try { go(new JSONObject().put("probe", "freeze_start").put("url", freeze)); } catch (Exception e) { out("FATAL " + e); } freezing = true; return; }
        String quic = getIntent().getStringExtra("quic");
        try { if (url != null) go(new JSONObject().put("probe", "relay_start").put("url", url)); if (quic != null) go(new JSONObject().put("probe", "quic_start").put("host", quic)); } catch (Exception e) { out("FATAL " + e); }
        cm.registerDefaultNetworkCallback(new ConnectivityManager.NetworkCallback() {
            private void tell(long handle) { try { go(new JSONObject().put("probe", "net_changed").put("handle", handle)); } catch (Exception e) { Log.i("NETLAB", "FATAL " + e); } }
            @Override public void onAvailable(Network n) { Log.i("NETLAB", "CB available handle=" + n.getNetworkHandle()); tell(n.getNetworkHandle()); }
            @Override public void onLost(Network n) { Log.i("NETLAB", "CB lost handle=" + n.getNetworkHandle()); tell(0); }
            @Override public void onCapabilitiesChanged(Network n, NetworkCapabilities nc) { Log.i("NETLAB", "CB caps handle=" + n.getNetworkHandle() + " wifi=" + nc.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) + " cellular=" + nc.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) + " validated=" + nc.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)); }
            @Override public void onLinkPropertiesChanged(Network n, LinkProperties lp) { Log.i("NETLAB", "CB link handle=" + n.getNetworkHandle() + " if=" + lp.getInterfaceName()); }
        });
    }

    private JSONObject timedJava(String method, int runs, java.util.concurrent.Callable<JSONArray> f) throws Exception {
        double[] ms = new double[runs]; JSONArray data = null; String err = null; int n = 0;
        for (int i = 0; i < runs; i++) { long t = System.nanoTime(); try { data = f.call(); } catch (Throwable e) { err = e.toString(); } ms[i] = (System.nanoTime() - t) / 1e6; n++; if (err != null) break; }
        double[] s = Arrays.copyOf(ms, n); Arrays.sort(s);
        JSONObject o = new JSONObject(); o.put("method", method); o.put("ok", err == null); if (err != null) o.put("err", err); o.put("median_ms", s[n / 2]); if (data != null) o.put("data", data); return o;
    }

    private void run(String only) throws Exception {
        out("device api=" + Build.VERSION.SDK_INT + " model=" + Build.MODEL + " targetSdk=" + getApplicationInfo().targetSdkVersion);
        ConnectivityManager cm = getSystemService(ConnectivityManager.class);
        List<String> dnsServers = new ArrayList<>();
        if (only == null || only.equals("ifaces")) {
            out("go ifaces " + go(new JSONObject().put("probe", "ifaces")));
            JSONObject kt = timedJava("ConnectivityManager: all networks' LinkProperties + NetworkCapabilities", 20, () -> {
                JSONArray a = new JSONArray(); Network active = cm.getActiveNetwork();
                for (Network n : cm.getAllNetworks()) {
                    LinkProperties lp = cm.getLinkProperties(n); NetworkCapabilities nc = cm.getNetworkCapabilities(n); if (lp == null || nc == null) continue;
                    StringBuilder sb = new StringBuilder(); sb.append(lp.getInterfaceName()).append(n.equals(active) ? " DEFAULT" : "").append(" handle=").append(n.getNetworkHandle());
                    sb.append(" transports=").append(nc.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) ? "wifi " : "").append(nc.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) ? "cellular " : "").append(nc.hasTransport(NetworkCapabilities.TRANSPORT_VPN) ? "vpn " : "").append(nc.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) ? "ethernet " : "");
                    sb.append(" validated=").append(nc.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)).append(" internet=").append(nc.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)).append(" metered=").append(!nc.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED));
                    sb.append(" addrs="); for (LinkAddress la : lp.getLinkAddresses()) sb.append(la.toString()).append(' ');
                    sb.append(" dns="); for (InetAddress d : lp.getDnsServers()) sb.append(d.getHostAddress()).append(' ');
                    sb.append(" privateDns=").append(lp.isPrivateDnsActive()).append(" mtu=").append(lp.getMtu());
                    a.put(sb.toString());
                }
                return a;
            });
            JSONObject ni = timedJava("java.net.NetworkInterface.getNetworkInterfaces", 20, () -> {
                JSONArray a = new JSONArray();
                for (NetworkInterface i : Collections.list(NetworkInterface.getNetworkInterfaces())) { StringBuilder sb = new StringBuilder(i.getName()).append(" up=").append(i.isUp()).append(" mtu=").append(i.getMTU()).append(' '); for (InetAddress x : Collections.list(i.getInetAddresses())) sb.append(x.getHostAddress()).append(' '); a.put(sb.toString()); }
                return a;
            });
            out("java ifaces " + new JSONArray().put(kt).put(ni));
        }
        Network active = cm.getActiveNetwork(); LinkProperties alp = active == null ? null : cm.getLinkProperties(active);
        if (alp != null) for (InetAddress d : alp.getDnsServers()) dnsServers.add(d.getHostAddress());
        if (only == null || only.equals("dns")) {
            for (String host : new String[] {"hermesh.io", "example.com"}) {
                out("go dns " + host + " " + go(new JSONObject().put("probe", "dns").put("host", host).put("servers", new JSONArray(dnsServers))));
                JSONObject j = timedJava("java InetAddress.getAllByName " + host, 5, () -> { JSONArray a = new JSONArray(); for (InetAddress x : InetAddress.getAllByName(host)) a.put(x.getHostAddress()); return a; });
                JSONObject k = active == null ? null : timedJava("java Network.getAllByName (bound to default network) " + host, 5, () -> { JSONArray a = new JSONArray(); for (InetAddress x : active.getAllByName(host)) a.put(x.getHostAddress()); return a; });
                out("java dns " + new JSONArray().put(j).put(k));
            }
        }
        if ("vpn".equals(only)) {
            Network def = cm.getActiveNetwork(); NetworkCapabilities dc = def == null ? null : cm.getNetworkCapabilities(def);
            out("vpn default network: " + def + " vpn=" + (dc != null && dc.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) + " wifi=" + (dc != null && dc.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)) + " if=" + (def == null ? null : cm.getLinkProperties(def).getInterfaceName()));
            Network wifi = null;
            for (Network n : cm.getAllNetworks()) { NetworkCapabilities nc = cm.getNetworkCapabilities(n); if (nc != null && nc.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) && !nc.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) wifi = n; }
            out("vpn wifi network: " + wifi + (wifi == null ? "" : " handle=" + wifi.getNetworkHandle() + " if=" + cm.getLinkProperties(wifi).getInterfaceName()));
            final Network w = wifi;
            for (boolean bound : new boolean[] {false, true}) {
                final boolean b = bound;
                out("java udp " + (b ? "bound with Network.bindSocket" : "not bound") + " " + timedJava("udp echo", 3, () -> {
                    try (java.net.DatagramSocket s = new java.net.DatagramSocket()) {
                        if (b) w.bindSocket(s);
                        s.setSoTimeout(2000);
                        byte[] m = "ping".getBytes();
                        s.send(new java.net.DatagramPacket(m, m.length, InetAddress.getByName("10.0.2.2"), 18090));
                        java.net.DatagramPacket r = new java.net.DatagramPacket(new byte[64], 64); s.receive(r);
                        return new JSONArray().put("echo " + new String(r.getData(), 0, r.getLength()));
                    }
                }));
            }
            out("go vpn " + go(new JSONObject().put("probe", "vpn").put("host", "10.0.2.2").put("handle", wifi == null ? 0 : wifi.getNetworkHandle())));
            return;
        }
        if (only == null || only.equals("dial")) out("go dial " + go(new JSONObject().put("probe", "dial").put("host", "hermesh.io")));
        if (only == null || only.equals("quic")) out("go quic " + go(new JSONObject().put("probe", "quic").put("url", "https://www.cloudflare.com/cdn-cgi/trace")));
    }
}
