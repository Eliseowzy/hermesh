package io.hermesh.lab3;

import android.app.Activity;
import android.hardware.biometrics.BiometricManager;
import android.hardware.biometrics.BiometricPrompt;
import android.os.CancellationSignal;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyInfo;
import android.security.keystore.KeyProperties;
import android.util.Base64;

import java.security.KeyFactory;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.KeyStore;
import java.security.PrivateKey;
import java.security.Signature;
import java.security.spec.ECGenParameterSpec;

// The root key as option B has it: P-256 in the Android Keystore, usable for a few seconds after the person is verified.
final class Keys {
    static final String ALIAS = "lab-root";

    static KeyGenParameterSpec spec(int secs, boolean strongBox) {
        KeyGenParameterSpec.Builder b = new KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_SIGN)
            .setAlgorithmParameterSpec(new ECGenParameterSpec("secp256r1"))
            .setDigests(KeyProperties.DIGEST_SHA256)
            .setUserAuthenticationRequired(true)
            .setUserAuthenticationParameters(secs, KeyProperties.AUTH_BIOMETRIC_STRONG | KeyProperties.AUTH_DEVICE_CREDENTIAL)
            .setUnlockedDeviceRequired(true)
            .setInvalidatedByBiometricEnrollment(false);
        if (strongBox) b.setIsStrongBoxBacked(true);
        return b.build();
    }

    static void create(int secs) throws Exception {
        KeyStore ks = KeyStore.getInstance("AndroidKeyStore"); ks.load(null);
        if (ks.containsAlias(ALIAS)) ks.deleteEntry(ALIAS);
        String strong;
        KeyPair kp;
        long t0 = System.nanoTime();
        try {
            KeyPairGenerator g = KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, "AndroidKeyStore");
            g.initialize(spec(secs, true)); kp = g.generateKeyPair(); strong = "yes";
        } catch (Exception e) {
            strong = "no (" + e.getClass().getSimpleName() + ")";
            KeyPairGenerator g = KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, "AndroidKeyStore");
            g.initialize(spec(secs, false)); kp = g.generateKeyPair();
        }
        long ms = (System.nanoTime() - t0) / 1000000;
        KeyInfo info = KeyFactory.getInstance(kp.getPrivate().getAlgorithm(), "AndroidKeyStore").getKeySpec(kp.getPrivate(), KeyInfo.class);
        MainActivity.log("KS created ms=" + ms + " strongbox=" + strong + " security_level=" + info.getSecurityLevel() + " auth_required=" + info.isUserAuthenticationRequired()
            + " auth_secs=" + info.getUserAuthenticationValidityDurationSeconds() + " auth_type=" + info.getUserAuthenticationType() + " hardware_enforced_auth=" + info.isUserAuthenticationRequirementEnforcedBySecureHardware()
            + " spki=" + Base64.encodeToString(kp.getPublic().getEncoded(), Base64.NO_WRAP));
    }

    // Signs each message; false at the first that the Keystore refuses.
    static boolean sign(String[] msgs, String tag) {
        for (int i = 0; i < msgs.length; i++) {
            long t0 = System.nanoTime();
            try {
                KeyStore ks = KeyStore.getInstance("AndroidKeyStore"); ks.load(null);
                Signature s = Signature.getInstance("SHA256withECDSA");
                s.initSign((PrivateKey) ks.getKey(ALIAS, null));
                s.update(Base64.decode(msgs[i], Base64.DEFAULT));
                byte[] sig = s.sign();
                MainActivity.log("KS sig tag=" + tag + " i=" + i + " ms=" + (System.nanoTime() - t0) / 1e6 + " b64=" + Base64.encodeToString(sig, Base64.NO_WRAP));
            } catch (Exception e) {
                MainActivity.log("KS sign_refused tag=" + tag + " i=" + i + " " + e.getClass().getName() + ": " + e.getMessage());
                return false;
            }
        }
        return true;
    }

    // Verifies the person, then signs the batch; with hold, goes on signing every 250 ms to find when the Keystore stops.
    static void authThenSign(Activity a, String[] msgs, String tag, boolean hold) {
        int can = a.getSystemService(BiometricManager.class).canAuthenticate(BiometricManager.Authenticators.BIOMETRIC_STRONG | BiometricManager.Authenticators.DEVICE_CREDENTIAL);
        MainActivity.log("KS can_authenticate=" + can);
        BiometricPrompt p = new BiometricPrompt.Builder(a).setTitle("批准 " + msgs.length + " 项签名").setSubtitle("lab")
            .setAllowedAuthenticators(BiometricManager.Authenticators.BIOMETRIC_STRONG | BiometricManager.Authenticators.DEVICE_CREDENTIAL).build();
        long shown = System.nanoTime();
        p.authenticate(new CancellationSignal(), a.getMainExecutor(), new BiometricPrompt.AuthenticationCallback() {
            @Override public void onAuthenticationSucceeded(BiometricPrompt.AuthenticationResult r) {
                long ok = System.nanoTime();
                MainActivity.log("KS auth ok tag=" + tag + " type=" + r.getAuthenticationType() + " after_ms=" + (ok - shown) / 1000000);
                new Thread(() -> {
                    boolean all = sign(msgs, tag);
                    MainActivity.log("KS batch tag=" + tag + " n=" + msgs.length + " all_signed=" + all + " batch_ms=" + (System.nanoTime() - ok) / 1000000);
                    if (!hold) return;
                    String[] one = {Base64.encodeToString("hold".getBytes(), Base64.NO_WRAP)};
                    while (sign(one, tag + "-hold")) { try { Thread.sleep(250); } catch (InterruptedException e) { return; } }
                    MainActivity.log("KS window tag=" + tag + " refused_after_ms=" + (System.nanoTime() - ok) / 1000000);
                }).start();
            }
            @Override public void onAuthenticationError(int code, CharSequence msg) { MainActivity.log("KS auth error tag=" + tag + " " + code + " " + msg); }
            @Override public void onAuthenticationFailed() { MainActivity.log("KS auth failed tag=" + tag); }
        });
    }
    // The other way to bind a key to the person: every use needs its own verification (validity 0, the
    // signature object handed to the prompt). One verification signs one message; the next is refused.
    static void perUse(Activity a) throws Exception {
        KeyStore ks = KeyStore.getInstance("AndroidKeyStore"); ks.load(null);
        String alias = "lab-peruse";
        if (ks.containsAlias(alias)) ks.deleteEntry(alias);
        KeyPairGenerator g = KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, "AndroidKeyStore");
        g.initialize(new KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_SIGN).setAlgorithmParameterSpec(new ECGenParameterSpec("secp256r1")).setDigests(KeyProperties.DIGEST_SHA256)
            .setUserAuthenticationRequired(true).setUserAuthenticationParameters(0, KeyProperties.AUTH_BIOMETRIC_STRONG | KeyProperties.AUTH_DEVICE_CREDENTIAL).build());
        PrivateKey key = g.generateKeyPair().getPrivate();
        Signature s = Signature.getInstance("SHA256withECDSA"); s.initSign(key);
        BiometricPrompt p = new BiometricPrompt.Builder(a).setTitle("逐次验证").setAllowedAuthenticators(BiometricManager.Authenticators.BIOMETRIC_STRONG | BiometricManager.Authenticators.DEVICE_CREDENTIAL).build();
        p.authenticate(new BiometricPrompt.CryptoObject(s), new CancellationSignal(), a.getMainExecutor(), new BiometricPrompt.AuthenticationCallback() {
            @Override public void onAuthenticationSucceeded(BiometricPrompt.AuthenticationResult r) {
                try {
                    Signature first = r.getCryptoObject().getSignature(); first.update("one".getBytes()); first.sign();
                    MainActivity.log("KS peruse: first message signed after the verification");
                    try { Signature again = Signature.getInstance("SHA256withECDSA"); again.initSign(key); again.update("two".getBytes()); again.sign(); MainActivity.log("KS peruse: second message signed with no new verification"); }
                    catch (Exception e) { MainActivity.log("KS peruse: second message refused without a new verification: " + e.getClass().getSimpleName()); }
                } catch (Exception e) { MainActivity.log("KS peruse error " + e); }
            }
            @Override public void onAuthenticationError(int code, CharSequence msg) { MainActivity.log("KS peruse auth error " + code + " " + msg); }
        });
    }
}
