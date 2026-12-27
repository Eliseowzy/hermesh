package io.hermesh.android

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import com.google.protobuf.ByteString
import hermesh.identity.v1.Identity
import hermesh.local.v1.Local
import io.hermesh.kit.CallerInfo
import io.hermesh.kit.Card
import io.hermesh.kit.L
import io.hermesh.kit.LocalAPI
import io.hermesh.kit.Refusal
import io.hermesh.kit.SigningPreview
import io.hermesh.kit.SigningRequest
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** A batch to sign, as the confirmation shows it: built from exactly the requests that are signed if the person approves. */
class Confirmation(val id: String, val requests: List<SigningRequest>, hints: SigningPreview.Hints) {
    val cards: List<Card>

    /** Non-empty: the batch cannot be shown in full and is refused. */
    val refusals: List<Refusal>

    /** The first setup: one line, with the cards behind Details. */
    val summary: String?

    /** The verification prompt. */
    val reason: String

    /** After signing a root cert that adds a device, or the cert of a machine that asked for them: the digits to type there. */
    val match: Match?

    init {
        var c: List<Card> = emptyList()
        var r: List<Refusal> = emptyList()
        try {
            c = SigningPreview.cards(requests, hints)
        } catch (e: SigningPreview.RefusalList) {
            r = e.refusals
        } catch (_: Exception) {
            r = requests.map { Refusal.Unsupported(it.type) }
        }
        cards = c
        refusals = r
        val firstSetup = cards.isNotEmpty() && SigningPreview.isFirstSetup(requests)
        summary = if (firstSetup) SigningPreview.firstSetupSummary else null
        // Everything comes from this app: the owner role runs in its process.
        reason = if (cards.isEmpty()) "" else SigningPreview.reason(cards, CallerInfo(program = null), SigningPreview.isReissue(requests, hints), firstSetup)
        match = if (cards.isEmpty()) null else requests.firstNotNullOfOrNull { SigningPreview.joinMatchCode(it, hints) }?.let { Match(it.label, it.digits) }
    }
}

data class Match(val label: String?, val digits: String)

/**
 * What the person already confirmed in the app, so the batch it causes goes straight to verification instead of a
 * second confirmation: the verification code they compared (approving a pairing), or the kind of change they chose.
 */
sealed class Expectation {
    data class Code(val code: String) : Expectation()
    data class Types(val types: Set<String>) : Expectation()
    data class Provider(val machine: String, val op: Identity.MaintainProvider) : Expectation()
    data object FirstSetup : Expectation()

    fun matches(c: Confirmation): Boolean {
        if (c.refusals.isNotEmpty() || c.cards.isEmpty()) return false
        return when (this) {
            is Code -> c.cards.any { it.code == code }
            is Provider -> {
                val request = c.requests.singleOrNull() ?: return false
                if (request.type != SigningPreview.ADMIN_COMMAND) return false
                val command = runCatching { SigningPreview.strict(request, Identity.AdminCommand.parser()) }.getOrNull() ?: return false
                command.targetMachineId == machine && command.commandCase == Identity.AdminCommand.CommandCase.MAINTAIN_PROVIDER && command.maintainProvider == op
            }
            is Types -> c.requests.all { it.type in types }
            FirstSetup -> c.summary != null || c.requests.all { it.type == SigningPreview.PAIRING_REQUEST || it.type == SigningPreview.OWNER_DEVICE_CERT }
        }
    }
}

/**
 * The owner role asks this app to create the root key and to sign with it. Each batch is signed only after the person
 * confirmed it: in the app's own sheet that led to it (Expectation), or in the signing sheet, which shows what the bytes
 * say. Every batch needs the fingerprint or the screen lock (docs/android-plan.md §6.1).
 */
class Signer(private val scope: CoroutineScope) {
    /** The batch waiting for the person in the signing sheet. */
    var shown by mutableStateOf<Confirmation?>(null)

    /** Two digits to type on the device or machine just approved. */
    var match by mutableStateOf<Match?>(null)

    /** The approval sheet shows a machine's digits itself, while set. */
    var inlineMatch = false

    /** Set while verification runs and the batch is signed. */
    var working by mutableStateOf(false)
    var failure by mutableStateOf<String?>(null)

    /** The root key turned out to be gone where it was needed; an alert says what that means (RootView). */
    var keyLost by mutableStateOf(false)

    private var api: LocalAPI? = null
    private var expected: Expectation? = null

    /** The person cancelled verification for a first setup: the batch was denied, and the page goes back to its button. */
    private var setupCancelled = false
    private val queued = HashMap<String, MutableList<SigningRequest>>()
    private val order = mutableListOf<String>()
    private val settling = HashMap<String, Job>()
    private val answered = HashSet<String>()
    private val cancelled = HashSet<String>()
    private var busy = false
    private var watching: Job? = null

    fun start(api: LocalAPI) {
        this.api = api
        watching?.cancel()
        watching = scope.launch { watch() }
    }

    /** Whether the root key keyID names is here; one that is gone is said to be. A Keystore that fails says nothing. */
    suspend fun holds(keyID: String): Boolean {
        if (keyID.isEmpty() || withContext(Dispatchers.Default) { runCatching { RootKey.has(keyID) }.getOrDefault(true) }) return true
        keyLost = true
        return false
    }

    /** The next batch was confirmed in the app already. */
    fun expect(e: Expectation) {
        expected = e
        setupCancelled = false
    }

    /** Whether the first setup just failed because the person cancelled verification; asking clears it. */
    fun cancelledSetup(): Boolean = setupCancelled.also { setupCancelled = false }

    private suspend fun watch() {
        while (kotlin.coroutines.coroutineContext.isActive) {
            api?.let { api ->
                try {
                    api.stream("WatchSigningRequests", Local.WatchSigningRequestsRequest.newBuilder().setCancel(true).build(), Local.SigningRequest.parser())
                        .collect { receive(it) }
                } catch (ce: CancellationException) {
                    throw ce
                } catch (_: Throwable) {
                }
            }
            delay(1000)
        }
    }

    private fun receive(r: SigningRequest) {
        if (r.cancel) return cancelBatch(r.batchId)
        if (r.requestId in answered) return
        if (r.createRootKey) {
            answered += r.requestId
            scope.launch { createKey(r) }
            return
        }
        if (r.deleteRootKey) {
            answered += r.requestId
            scope.launch { deleteKey(r) }
            return
        }
        val reqs = queued.getOrPut(r.batchId) { mutableListOf() }
        if (reqs.any { it.requestId == r.requestId }) return
        if (reqs.isEmpty()) order += r.batchId
        reqs += r
        val id = r.batchId
        settling[id]?.cancel()
        // A batch's requests arrive one by one: wait until they stop.
        settling[id] = scope.launch {
            delay(150)
            settling.remove(id)
            next()
        }
    }

    private fun next() {
        if (busy || shown != null) return
        val id = order.firstOrNull { it !in settling } ?: return
        val reqs = queued.remove(id) ?: return
        order.remove(id)
        busy = true
        scope.launch {
            val h = hints()
            if (cancelled.remove(id)) return@launch finish()
            val c = Confirmation(id, reqs, h)
            if (c.refusals.isNotEmpty()) {
                reject(c)
                failure = L("Denied: Hermesh can’t show this request in full. %@", c.refusals.joinToString(" ") { it.text })
                return@launch finish()
            }
            val e = expected
            if (e != null && e.matches(c)) {
                expected = null
                approve(c, quiet = e == Expectation.FirstSetup)
            } else {
                shown = c
            }
        }
    }

    /** The person approved the batch in the signing sheet. */
    fun approveShown() {
        val c = shown ?: return
        scope.launch { approve(c) }
    }

    /** The person denied the batch in the signing sheet. */
    fun rejectShown() {
        val c = shown ?: return
        reject(c)
        shown = null
        finish()
    }

    private fun cancelBatch(id: String) {
        if (id.isEmpty()) return
        settling.remove(id)?.cancel()
        queued.remove(id)
        order.remove(id)
        val s = shown
        if (s != null && s.id == id) {
            if (working) {
                if (cancelled.size > 64) cancelled.clear()
                cancelled += id
            } else {
                shown = null
                finish()
            }
        } else if (busy && s == null) {
            if (cancelled.size > 64) cancelled.clear()
            cancelled += id
        }
    }

    /** quiet: a cancelled verification denies the batch instead of showing the sheet (the first setup's page asks again). */
    private suspend fun approve(c: Confirmation, quiet: Boolean = false) {
        working = true
        try {
            val keyID = c.requests.firstOrNull()?.rootKeyId ?: ""
            if (!holds(keyID)) {
                reject(c)
                shown = null
                return finish()
            }
            if (!Authentication.confirm(c.reason)) {
                if (quiet) {
                    setupCancelled = true
                    reject(c)
                    return finish()
                }
                // Not confirmed: the sheet stays, to try again or deny.
                if (shown == null) shown = c
                return
            }
            try {
                val sigs = RootKey.sign(c.requests.map { it.message.toByteArray() }, keyID) { Authentication.confirm(c.reason) }
                for ((r, sig) in c.requests.zip(sigs)) {
                    answered += r.requestId
                    api?.call(
                        "CompleteSigningRequest",
                        Local.CompleteSigningRequestRequest.newBuilder().setRequestId(r.requestId).setSignature(ByteString.copyFrom(sig)).build(),
                        Local.CompleteSigningRequestResponse.parser(),
                    )
                }
                shown = null
                val m = c.match
                if (m != null && !inlineMatch) match = m
            } catch (ce: CancellationException) {
                throw ce
            } catch (e: Throwable) {
                if (cancelled.remove(c.id)) {
                    shown = null
                    return finish()
                }
                reject(c)
                shown = null
                failure = L("Nothing was signed: %@", e.message ?: e.toString())
            }
            finish()
        } finally {
            working = false
        }
    }

    private fun finish() {
        busy = false
        next()
    }

    private fun reject(c: Confirmation) {
        val reqs = c.requests.filter { it.requestId !in answered }
        reqs.forEach { answered += it.requestId }
        val api = api ?: return
        scope.launch {
            for (r in reqs) {
                runCatching {
                    api.call("CompleteSigningRequest", Local.CompleteSigningRequestRequest.newBuilder().setRequestId(r.requestId).setRejected(true).build(),
                        Local.CompleteSigningRequestResponse.parser())
                }
            }
        }
    }

    /** The owner role needs a new root key: create it and answer with its public key. Creating it needs no verification; every use does. */
    private suspend fun createKey(r: SigningRequest) {
        val c = Local.CompleteSigningRequestRequest.newBuilder().setRequestId(r.requestId)
        try {
            c.publicKey = ByteString.copyFrom(withContext(Dispatchers.Default) { RootKey.create() })
        } catch (ce: CancellationException) {
            throw ce
        } catch (e: Throwable) {
            c.rejected = true
            failure = e.message ?: e.toString()
        }
        runCatching { api?.call("CompleteSigningRequest", c.build(), Local.CompleteSigningRequestResponse.parser()) }
    }

    /** The owner role no longer uses a root key (the phone left that owner): delete it, without asking. */
    private suspend fun deleteKey(r: SigningRequest) {
        val c = Local.CompleteSigningRequestRequest.newBuilder().setRequestId(r.requestId)
        try {
            withContext(Dispatchers.Default) { RootKey.delete(r.rootKeyId) }
        } catch (ce: CancellationException) {
            throw ce
        } catch (_: Throwable) {
            c.rejected = true
        }
        runCatching { api?.call("CompleteSigningRequest", c.build(), Local.CompleteSigningRequestResponse.parser()) }
    }

    /** Names and "before" values for the cards, from the owner's lists. */
    private suspend fun hints(): SigningPreview.Hints {
        val core = api ?: return SigningPreview.Hints()
        val api = AppAPI(core)
        val devices = scope.async { runCatching { api.devices() }.getOrNull() }
        val machines = scope.async { runCatching { api.machines() }.getOrNull() }
        val clients = scope.async { runCatching { api.clients() }.getOrNull() }
        return SigningPreview.Hints(
            machineNames = machines.await()?.associate { it.machineId to it.machineName } ?: emptyMap(),
            clients = clients.await()?.associateBy { it.grantId } ?: emptyMap(),
            devices = devices.await()?.associate { it.keyId to it.label },
        )
    }
}
