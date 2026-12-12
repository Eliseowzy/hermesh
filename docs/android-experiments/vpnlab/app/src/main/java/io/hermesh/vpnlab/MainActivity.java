package io.hermesh.vpnlab;

import android.app.Activity;
import android.content.Intent;
import android.net.VpnService;
import android.os.Bundle;
import android.util.Log;

public class MainActivity extends Activity {
    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        Intent ask = VpnService.prepare(this);
        Log.i("vpnlab", "prepare needs consent=" + (ask != null));
        if (ask == null) startService(new Intent(this, LabVpn.class).putExtra("mode", getIntent().getStringExtra("mode")));
        finish();
    }
}
