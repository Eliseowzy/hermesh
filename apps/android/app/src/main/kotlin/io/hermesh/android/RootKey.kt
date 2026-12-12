package io.hermesh.android

import android.app.KeyguardManager
import android.content.Context
import android.hardware.biometrics.BiometricManager.Authenticators
import android.hardware.biometrics.BiometricPrompt
import android.os.CancellationSignal
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.security.keystore.UserNotAuthenticatedException
import io.hermesh.kit.L
import io.hermesh.kit.SigningPreview
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import java.security.KeyPairGenerator
import java.security.KeyStore
import java.security.PrivateKey
import java.security.Signature
import java.security.spec.ECGenParameterSpec
import java.util.UUID
import kotlin.coroutines.resume

/**
 * The owner root keys of this phone, one per profile the owner role keeps (one per owner the phone belongs to): P-256
 * in the Android Keystore, StrongBox where the phone has one, usable for a few seconds after the person was verified
 * with a strong biometric or the screen lock (option B, docs/android-plan.md §6.1). Signatures are ASN.1 DER
 * ECDSA-P256 over SHA-256(message); public keys are SPKI DER, as on iOS.
 */
object RootKey {
    private const val PREFIX = "hermesh.root."

    /** How long a verification lets the key sign: a batch is signed within it. */
    private const val WINDOW_SECONDS = 5

    private fun store() = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }

    private fun spec(alias: String, strongBox: Boolean) = KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_SIGN)
        .setAlgorithmParameterSpec(ECGenParameterSpec("secp256r1"))
        .setDigests(KeyProperties.DIGEST_SHA256)
        .setUserAuthenticationRequired(true)
        .setUserAuthenticationParameters(WINDOW_SECONDS, KeyProperties.AUTH_BIOMETRIC_STRONG or KeyProperties.AUTH_DEVICE_CREDENTIAL)
        .setUnlockedDeviceRequired(true)
        .setInvalidatedByBiometricEnrollment(false)
        .apply { if (strongBox) setIsStrongBoxBacked(true) }
        .build()

    /** Whether the phone has a screen lock: without one the Keystore makes no key that needs it. */
    fun deviceSecure(): Boolean = (HermeshApp.instance.getSystemService(Context.KEYGUARD_SERVICE) as KeyguardManager).isDeviceSecure

    /** Creates a new root key, keeping the others, and returns its public key (SPKI DER). */
    fun create(): ByteArray {
        if (!deviceSecure()) throw IllegalStateException(L("Set a screen lock on this phone first: Hermesh keeps its key behind it."))
        val alias = PREFIX + UUID.randomUUID()
        val pair = try {
            KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, "AndroidKeyStore").apply { initialize(spec(alias, true)) }.generateKeyPair()
        } catch (_: Exception) {
            // No StrongBox on this phone: the TEE.
            KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, "AndroidKeyStore").apply { initialize(spec(alias, false)) }.generateKeyPair()
        }
        return pair.public.encoded
    }

    /**
     * Signs every message with the key keyID names. The person was just verified; should the window close before the
     * batch is done, `verify` asks again and the rest is signed after it.
     */
    suspend fun sign(messages: List<ByteArray>, keyID: String, verify: suspend () -> Boolean): List<ByteArray> {
        val key = withContext(Dispatchers.Default) { keys().firstOrNull { it.first == keyID }?.second }
            ?: throw IllegalStateException(L("This iPhone does not have that owner key"))
        val out = ArrayList<ByteArray>(messages.size)
        for (m in messages) {
            val sig = try {
                withContext(Dispatchers.Default) { signOne(key, m) }
            } catch (_: UserNotAuthenticatedException) {
                if (!verify()) throw IllegalStateException(L("Not verified"))
                withContext(Dispatchers.Default) { signOne(key, m) }
            }
            out += sig
        }
        return out
    }

    private fun signOne(key: PrivateKey, message: ByteArray): ByteArray =
        Signature.getInstance("SHA256withECDSA").run {
            initSign(key)
            update(message)
            sign()
        }

    /** Forgets the key keyID names (the phone left that owner). */
    fun delete(keyID: String) {
        val ks = store()
        for (alias in ks.aliases().toList().filter { it.startsWith(PREFIX) }) {
            val pub = ks.getCertificate(alias)?.publicKey?.encoded ?: continue
            if (SigningPreview.keyId(pub) == keyID) ks.deleteEntry(alias)
        }
    }

    /** Whether the key keyID names is still here (a screen lock removed takes the keys with it). */
    fun has(keyID: String): Boolean = keys().any { it.first == keyID }

    /** The keys with the ids the owner role names them by. */
    private fun keys(): List<Pair<String, PrivateKey>> {
        val ks = store()
        return ks.aliases().toList().filter { it.startsWith(PREFIX) }.mapNotNull { alias ->
            val pub = ks.getCertificate(alias)?.publicKey?.encoded ?: return@mapNotNull null
            val key = ks.getKey(alias, null) as? PrivateKey ?: return@mapNotNull null
            SigningPreview.keyId(pub) to key
        }
    }
}

/**
 * The fingerprint (or face, where it is strong) or the screen lock, for one decision. End-to-end tests on an emulator
 * that has neither run with -HermeshTestApprove in a debug build: the tap on Approve is then the whole decision.
 */
object Authentication {
    val skipped: Boolean get() = BuildConfig.DEBUG && LaunchArgs.has("-HermeshTestApprove")

    /** Whether the person confirmed. reason names the decision, from the signed bytes. */
    suspend fun confirm(reason: String): Boolean {
        if (skipped) return true
        val activity = Activities.current ?: return false
        return withContext(Dispatchers.Main) {
            suspendCancellableCoroutine { k ->
                val cancel = CancellationSignal()
                k.invokeOnCancellation { cancel.cancel() }
                val prompt = BiometricPrompt.Builder(activity)
                    .setTitle(reason.ifEmpty { "Hermesh" })
                    .setAllowedAuthenticators(Authenticators.BIOMETRIC_STRONG or Authenticators.DEVICE_CREDENTIAL)
                    .build()
                prompt.authenticate(cancel, activity.mainExecutor, object : BiometricPrompt.AuthenticationCallback() {
                    override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult) {
                        if (k.isActive) k.resume(true)
                    }

                    override fun onAuthenticationError(errorCode: Int, errString: CharSequence) {
                        if (k.isActive) k.resume(false)
                    }
                })
            }
        }
    }
}

/**
 * What the app was launched with for tests, as iOS reads ProcessInfo's arguments (-DemoDarkAppearance, ...): the
 * `args` string array extra of the launching intent, honored in debug builds only.
 */
object LaunchArgs {
    @Volatile
    var args: List<String> = emptyList()

    fun has(flag: String): Boolean = flag in args
}
