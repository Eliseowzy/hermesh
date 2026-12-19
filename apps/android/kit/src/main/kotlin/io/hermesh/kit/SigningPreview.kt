package io.hermesh.kit

import com.google.protobuf.ByteString
import com.google.protobuf.CodedOutputStream
import com.google.protobuf.ExtensionRegistryLite
import com.google.protobuf.GeneratedMessageLite
import com.google.protobuf.MessageLite
import com.google.protobuf.Parser
import com.google.protobuf.UnknownFieldSetLite
import hermesh.identity.v1.Identity
import hermesh.local.v1.Local
import java.io.ByteArrayOutputStream
import java.net.URI
import java.security.MessageDigest

typealias SigningRequest = Local.SigningRequest

/** Who started a signing request: the local process the core saw make the call. A hint for the person, not proof. */
data class CallerInfo(
    /** The program's file name; null for the Hermesh app itself, "" when unknown. */
    val program: String?,
    /** Its executable path, shown with the warning ("" when unknown). */
    val path: String = "",
) {
    val isHermesh get() = program == null

    val label: String
        get() = when (program) {
            null -> kitL("Requested by the Hermesh app")
            "" -> kitL("Requested by an unknown program")
            else -> kitL("Requested by %@", program)
        }
}

/** One request as the confirmation panel shows it. */
data class Card(
    val type: String,
    /** Who wants what. */
    val title: String,
    /** Who is asking / who it is about ("": not shown). */
    val who: String,
    /** A verification code the person compares with what the other side shows (pairing approvals). */
    val code: String? = null,
    val lines: List<String>,
    /** What stays on the card when there are rows: the scope as label and value, in place of lines. */
    val rows: List<CardRow> = emptyList(),
    /** What approving does. */
    val why: String,
    val warning: String? = null,
    /** Identifiers (ids, fingerprints) for whoever wants them, behind ⓘ. */
    val ids: List<String> = emptyList(),
)

data class CardRow(val kind: Kind, val value: String) {
    /** What the row is about: gives it its label (and, in the panel, its icon). */
    enum class Kind {
        Project, Machine, CodingAgent, Expires, Device, TrustedDevices, Extra;

        val label: String
            get() = when (this) {
                Project -> kitL("Projects")
                Machine -> kitL("Machines")
                CodingAgent -> kitL("Coding agents")
                Expires -> kitL("Expires")
                Device -> kitL("Device")
                TrustedDevices -> kitL("Trusted devices")
                Extra -> kitL("Also")
            }
    }

    val label get() = kind.label
}

/** Why a request cannot be shown in full, so the signer refuses it. */
sealed class Refusal(val type: String) : Exception() {
    class MessageMismatch(type: String) : Refusal(type)
    class UnknownType(type: String) : Refusal(type)
    class Unparseable(type: String) : Refusal(type)
    class UnknownFields(type: String) : Refusal(type)
    class Unsupported(type: String) : Refusal(type)

    val text: String
        get() = when (this) {
            is MessageMismatch -> kitL("What would be signed doesn’t match what would be shown (%@).", type)
            is UnknownType -> kitL("Hermesh doesn’t recognize this kind of request (%@).", type)
            is Unparseable -> kitL("The request can’t be parsed (%@).", type)
            is UnknownFields -> kitL("The request contains something Hermesh doesn’t recognize (%@). Hermesh may need an update.", type)
            is Unsupported -> kitL("Hermesh can’t show this request in full (%@).", type)
        }

    override val message get() = text
    override fun equals(other: Any?) = other is Refusal && other::class == this::class && other.type == type
    override fun hashCode() = 31 * this::class.hashCode() + type.hashCode()
}

/** The device a preview is shown on, for the words that name it. */
enum class DeviceKind { Mac, Phone }

/**
 * Renders what the owner is about to sign, parsed by the signer itself from the exact bytes that will be signed (never
 * from text the core supplies). A request it cannot show in full is refused. A port of SigningPreview.swift.
 */
object SigningPreview {
    /** Where this preview runs; the app sets Phone at launch. */
    @Volatile var device = DeviceKind.Mac

    /** The Mac's words or the phone's. */
    private inline fun on(mac: () -> String, phone: () -> String) = if (device == DeviceKind.Mac) mac() else phone()

    const val OWNER_DEVICE_CERT = "hermesh.identity.v1.OwnerDeviceCert"
    const val ROOT_CERT = "hermesh.identity.v1.RootCert"
    const val PAIRING_REQUEST = "hermesh.identity.v1.PairingRequest"
    const val MACHINE_CERT = "hermesh.identity.v1.MachineCert"
    const val GRANT = "hermesh.identity.v1.Grant"
    const val ADMIN_COMMAND = "hermesh.identity.v1.AdminCommand"
    const val ERASE_ORDER = "hermesh.identity.v1.EraseOrder"
    const val SHARE = "hermesh.identity.v1.Share"

    fun signingInput(type: String, body: ByteArray): ByteArray =
        "hermesh-sig-v1\u0000".toByteArray() + type.toByteArray() + byteArrayOf(0) + body

    /** Display hints from the core's lists, for names and "before" values. Only the ids come from the signed bytes. */
    data class Hints(
        val machineNames: Map<String, String> = emptyMap(),
        /** By grant id. */
        val clients: Map<String, Local.Client> = emptyMap(),
        /** Trusted devices (key id → name); null when they could not be listed. */
        val devices: Map<String, String>? = null,
    )

    class RefusalList(val refusals: List<Refusal>) : Exception(refusals.joinToString("\n") { it.text })

    /** The cards of a batch, in order. Throws when any request can't be shown in full: the whole batch is refused. */
    fun cards(reqs: List<SigningRequest>, hints: Hints = Hints()): List<Card> {
        val reissue = isReissue(reqs, hints)
        val cards = mutableListOf<Card>()
        val refusals = mutableListOf<Refusal>()
        for (r in reqs) {
            try {
                cards += card(r, hints, reissue)
            } catch (e: Refusal) {
                refusals += e
            } catch (_: Exception) {
                refusals += Refusal.Unsupported(r.type)
            }
        }
        if (refusals.isNotEmpty()) throw RefusalList(refusals)
        return cards
    }

    /** A batch that removes a trusted device re-issues, unchanged, what it had signed. Told from the signed root cert. */
    fun isReissue(reqs: List<SigningRequest>, hints: Hints): Boolean {
        if (reqs.size <= 1) return false
        val devices = hints.devices ?: return false
        val r = reqs.firstOrNull { it.type == ROOT_CERT } ?: return false
        val c = runCatching { strict(r, Identity.RootCert.parser()) }.getOrNull() ?: return false
        if (c.version <= 1) return false
        val keys = c.rootKeysList.map { keyId(it.publicKey.toByteArray()) }.toSet()
        return devices.keys.any { it !in keys }
    }

    /** The panel's one line for the first setup. */
    val firstSetupSummary: String
        get() = on(
            { kitL("Creates your owner key in this Mac’s Secure Enclave. Without it, no one can use the services on your computers, and only you can approve, with Touch ID.") },
            { kitL("Creates your owner key in this iPhone’s Secure Enclave. Without it, no one can use the services on your computers, and only you can approve, with Face ID.") },
        )

    /**
     * The owner's first setup, told from the signed bytes: the first root cert with its one key, this device's device
     * cert, and (if allowed) its own machine cert, all for that owner. It grants nobody else anything.
     */
    fun isFirstSetup(reqs: List<SigningRequest>): Boolean {
        val roots = reqs.filter { it.type == ROOT_CERT }
        if (roots.size != 1) return false
        val c = runCatching { strict(roots[0], Identity.RootCert.parser()) }.getOrNull() ?: return false
        if (c.version != 1L || c.rootKeysCount != 1) return false
        val key = keyId(c.getRootKeys(0).publicKey.toByteArray())
        return reqs.all { r ->
            when (r.type) {
                ROOT_CERT -> true
                OWNER_DEVICE_CERT -> runCatching { strict(r, Identity.OwnerDeviceCert.parser()) }.getOrNull()?.ownerId == c.ownerId
                MACHINE_CERT -> runCatching { strict(r, Identity.MachineCert.parser()) }.getOrNull()?.let { it.ownerId == c.ownerId && it.deviceKeyId == key } ?: false
                else -> false
            }
        }
    }

    /**
     * Parses the body, then requires that what was parsed re-serializes to exactly the bytes to be signed and holds no
     * field this signer doesn't know: a body with an unknown field (or an encoding the core would not produce) is
     * refused. The core marshals deterministically, a map's entries sorted by key, as this does.
     */
    fun <M : MessageLite> strict(r: SigningRequest, parser: Parser<M>): M {
        val m = try {
            parser.parseFrom(r.body, ExtensionRegistryLite.getEmptyRegistry())
        } catch (_: Exception) {
            throw Refusal.Unparseable(r.type)
        }
        if (hasUnknownFields(m)) throw Refusal.UnknownFields(r.type)
        val out = ByteArrayOutputStream()
        val coded = CodedOutputStream.newInstance(out)
        coded.useDeterministicSerialization()
        m.writeTo(coded)
        coded.flush()
        if (!out.toByteArray().contentEquals(r.body.toByteArray())) throw Refusal.UnknownFields(r.type)
        return m
    }

    private val unknownFieldsField = GeneratedMessageLite::class.java.getDeclaredField("unknownFields").apply { isAccessible = true }

    /** Whether m, or any message inside it, kept a field its schema doesn't have. */
    internal fun hasUnknownFields(m: Any?): Boolean {
        if (m !is GeneratedMessageLite<*, *>) return false
        if (unknownFieldsField.get(m) != UnknownFieldSetLite.getDefaultInstance()) return true
        var c: Class<*>? = m.javaClass
        while (c != null && c != GeneratedMessageLite::class.java) {
            for (f in c.declaredFields) {
                if (java.lang.reflect.Modifier.isStatic(f.modifiers)) continue
                f.isAccessible = true
                val v = f.get(m)
                val unknown = when (v) {
                    is GeneratedMessageLite<*, *> -> hasUnknownFields(v)
                    is List<*> -> v.any { hasUnknownFields(it) }
                    is Map<*, *> -> v.values.any { hasUnknownFields(it) }
                    else -> false
                }
                if (unknown) return true
            }
            c = c.superclass
        }
        return false
    }

    fun card(r: SigningRequest, hints: Hints = Hints(), reissue: Boolean = false): Card {
        if (!r.message.toByteArray().contentEquals(signingInput(r.type, r.body.toByteArray()))) throw Refusal.MessageMismatch(r.type)
        return when (r.type) {
            OWNER_DEVICE_CERT -> {
                val m = strict(r, Identity.OwnerDeviceCert.parser())
                Card(r.type, title = on({ kitL("Issue this Mac a certificate for end-to-end connections") }, { kitL("Issue this iPhone a certificate for end-to-end connections") }),
                    who = "", lines = emptyList(),
                    why = on({ kitL("Once approved, Hermesh on this Mac uses it for end-to-end encrypted connections to your machines, to view and manage your tasks and machines.") },
                        { kitL("Once approved, Hermesh on this iPhone uses it for end-to-end encrypted connections to your machines, to view and manage your tasks and machines.") }),
                    ids = listOf(kitL("Device name: %@", m.label), kitL("Fingerprint: %@", fingerprint(m.devicePublicKey.toByteArray()))))
            }
            ROOT_CERT -> {
                val c = describeRoot(strict(r, Identity.RootCert.parser()), hints)
                // A device found by the code it shows: that code binds its key.
                if (r.confirmed) c.copy(code = null) else c
            }
            PAIRING_REQUEST -> {
                val p = strict(r, Identity.PairingRequest.parser())
                if (p.kind != Identity.PairingKind.PAIRING_KIND_DEVICE) throw Refusal.Unsupported(r.type)
                Card(r.type, title = on({ kitL("Add this Mac to your Hermesh") }, { kitL("Add this iPhone to your Hermesh") }), who = "",
                    code = verificationCode(Identity.PairingKind.PAIRING_KIND_DEVICE, p.subjectPublicKey.toByteArray(), p.ownerId), lines = emptyList(),
                    why = on({ kitL("This sends a join request to your existing devices. Check the same code on one of them and approve, and this Mac becomes a trusted device.") },
                        { kitL("This sends a join request to your existing devices. Check the same code on one of them and approve, and this iPhone becomes a trusted device.") }),
                    ids = listOf(kitL("Device name: %@", p.label), kitL("Owner identity ID: %@", p.ownerId)))
            }
            MACHINE_CERT -> {
                val c = describeMachine(strict(r, Identity.MachineCert.parser()), hints, reissue)
                // Found by the code its terminal shows: that code binds its key, so there is nothing to compare.
                if (r.confirmed) c.copy(code = null) else c
            }
            GRANT -> {
                val g = strict(r, Identity.Grant.parser())
                if (g.taskVisibility == Identity.TaskVisibility.UNRECOGNIZED) throw Refusal.Unsupported(r.type)
                if (g.maxRuntimeMode == Identity.RuntimeMode.UNRECOGNIZED) throw Refusal.Unsupported(r.type)
                val c = describeGrant(g, hints, reissue)
                // The person already said, signed in to their account, that this agent is theirs.
                if (r.confirmed) c.copy(code = null) else c
            }
            ADMIN_COMMAND -> describeAdmin(strict(r, Identity.AdminCommand.parser()), hints)
            SHARE -> {
                val s = strict(r, Identity.Share.parser())
                // Only what this version can tell in full: one session, with one person, in a role it can name.
                if (s.granteeCase != Identity.Share.GranteeCase.PERSON_OWNER_ID || s.personOwnerId.isEmpty() ||
                    s.resourceCase != Identity.Share.ResourceCase.SESSION_ID || s.sessionId.isEmpty() ||
                    s.role !in shareRoles || s.viaTeamId.isNotEmpty()
                ) throw Refusal.Unsupported(r.type)
                describeShare(s, hints)
            }
            ERASE_ORDER -> {
                val e = strict(r, Identity.EraseOrder.parser())
                Card(r.type, title = kitL("Erase everything in your Hermesh"), who = "", lines = emptyList(),
                    why = on({ kitL("Once approved, Hermesh on all your trusted devices and machines, this Mac included, erases its keys, tasks and settings, and your agents are disconnected. This can’t be undone.") },
                        { kitL("Once approved, Hermesh on all your trusted devices and machines, this iPhone included, erases its keys, tasks and settings, and your agents are disconnected. This can’t be undone.") }),
                    warning = kitL("Approve only if you started erasing everything yourself."),
                    ids = listOf(kitL("Owner identity ID: %@", e.ownerId), kitL("Erase ID: %@", e.eraseId)))
            }
            else -> throw Refusal.UnknownType(r.type)
        }
    }

    /** The owner's trusted devices change: compared with the devices the core lists, by key ids from the signed bytes. */
    private fun describeRoot(c: Identity.RootCert, hints: Hints): Card {
        val type = ROOT_CERT
        val keys = c.rootKeysList.map { keyId(it.publicKey.toByteArray()) to it }
        val names = keys.map { it.second.label.ifEmpty { kitL("Unnamed device") } }
        if (c.version == 1L) {
            return Card(type, title = kitL("Create your owner identity"), who = "", lines = emptyList(),
                why = on({ kitL("Once approved, this Mac becomes your first trusted device; any device that joins later must be approved by a trusted device.") },
                    { kitL("Once approved, this iPhone becomes your first trusted device; any device that joins later must be approved by a trusted device.") }),
                ids = listOf(kitL("Owner identity ID: %@", c.ownerId), kitL("Device name: %@", names.firstOrNull() ?: "")))
        }
        val lines = mutableListOf(kitL("Your trusted devices after this: %@", list(names)))
        // What the cert says of MCP connections, whatever else it changes.
        when (c.custodialPolicy) {
            Identity.CustodialPolicy.CUSTODIAL_POLICY_ALLOWED -> lines += kitL("MCP connections: on")
            Identity.CustodialPolicy.CUSTODIAL_POLICY_DENIED -> lines += kitL("MCP connections: off")
            else -> {}
        }
        val devices = hints.devices
            ?: return Card(type, title = kitL("Update your list of trusted devices"), who = kitL("Your trusted devices"), lines = lines,
                why = kitL("Once approved, the list above becomes your trusted devices."))
        val added = keys.filter { devices[it.first] == null }
        val removed = devices.filter { d -> keys.none { it.first == d.key } }.entries.sortedBy { it.key }
        added.firstOrNull()?.let { (_, a) ->
            return Card(type, title = kitL("Add “%@” as a trusted device", a.label), who = "",
                code = verificationCode(Identity.PairingKind.PAIRING_KIND_DEVICE, a.publicKey.toByteArray(), c.ownerId), lines = lines,
                rows = listOf(CardRow(CardRow.Kind.Device, a.label), CardRow(CardRow.Kind.TrustedDevices, kitL("%lld in all once it joins", keys.size))),
                why = on({ kitL("Uses your owner key to make it a trusted device too, able to approve agents, machines and new devices just like this Mac.") },
                    { kitL("Uses your owner key to make it a trusted device too, able to approve agents, machines and new devices just like this iPhone.") }),
                warning = kitL("Approve only if that device is in your hands."))
        }
        removed.firstOrNull()?.let { r ->
            return Card(type, title = kitL("Remove trusted device “%@”", r.value), who = kitL("Device “%@”", r.value), lines = lines,
                why = on({ kitL("Once approved, it can no longer approve anything, and its own machine is removed with it; this Mac reissues the machine and personal agent credentials it signed.") },
                    { kitL("Once approved, it can no longer approve anything, and its own machine is removed with it; this iPhone reissues the machine and personal agent credentials it signed.") }))
        }
        // The same devices: the cert is the owner's choice about MCP connections.
        return when (c.custodialPolicy) {
            Identity.CustodialPolicy.CUSTODIAL_POLICY_ALLOWED -> Card(type, title = kitL("Turn on MCP connections"), who = "", lines = lines,
                why = kitL("Apps such as ChatGPT and Claude can then ask to connect through a server that holds their key. You still approve each one."),
                warning = kitL("That server can act as those connections within what you approve. If it is compromised, so can an attacker."))
            Identity.CustodialPolicy.CUSTODIAL_POLICY_DENIED -> Card(type, title = kitL("Turn off MCP connections"), who = "", lines = lines,
                why = kitL("Nothing reaches your machines by MCP any more: every MCP connection is disconnected. Agents connected by the CLI are not affected."))
            else -> Card(type, title = kitL("Update your list of trusted devices"), who = kitL("Your trusted devices"), lines = lines,
                why = kitL("Once approved, the list above becomes your trusted devices."))
        }
    }

    /** A machine cert is the machine's key: its name is a setting, shown from the core's list when already known. */
    private fun describeMachine(m: Identity.MachineCert, hints: Hints, reissue: Boolean): Card {
        val type = MACHINE_CERT
        val id = kitL("Machine ID: %@", m.machineId)
        hints.machineNames[m.machineId]?.let { name ->
            return Card(type, title = kitL("Reissue the certificate of machine “%@”", name), who = kitL("Machine “%@” (already yours)", name), lines = listOf(id),
                why = if (reissue) on({ kitL("Once approved, this machine stays yours, unchanged, now signed by this Mac.") },
                    { kitL("Once approved, this machine stays yours, unchanged, now signed by this iPhone.") })
                else kitL("Once approved, this machine stays yours."))
        }
        if (m.deviceKeyId.isNotEmpty()) {
            return Card(type, title = kitL("Share the agents on this Mac"), who = "", lines = emptyList(),
                why = kitL("Once approved, trusted clients you grant access can use and control the agents on this Mac, over end-to-end encrypted connections. You can turn this off in Settings at any time."),
                ids = listOf(id, kitL("Fingerprint: %@", fingerprint(m.machinePublicKey.toByteArray()))))
        }
        return Card(type, title = kitL("Approve a new machine"), who = kitL("Machine ID %@…", m.machineId.take(12)),
            code = verificationCode(Identity.PairingKind.PAIRING_KIND_MACHINE, m.machinePublicKey.toByteArray(), m.ownerId),
            lines = listOf(id, kitL("Fingerprint: %@", fingerprint(m.machinePublicKey.toByteArray()))),
            why = kitL("Once approved, this machine becomes yours, and agents you grant access can start tasks and run commands on it. Approve only if you know this machine; you can remove it later from the machine list."),
            warning = kitL("If the verification code doesn’t match, this isn’t the machine in front of you."))
    }

    private val shareRoles = setOf(Identity.ShareRole.SHARE_ROLE_OBSERVER, Identity.ShareRole.SHARE_ROLE_COLLABORATOR, Identity.ShareRole.SHARE_ROLE_COLLABORATOR_DIRECT)

    internal fun sanitizeSigningLabel(raw: String, fallback: String): String {
        val sb = StringBuilder(raw.length)
        var i = 0
        while (i < raw.length) {
            val cp = raw.codePointAt(i)
            i += Character.charCount(cp)
            if (cp == 0x09 || cp == 0x0A || cp == 0x0B || cp == 0x0C || cp == 0x0D || cp == 0x85 || cp == 0x2028 || cp == 0x2029) {
                sb.append(' ')
                continue
            }
            val isBidi = cp == 0x061C || cp == 0x200E || cp == 0x200F || cp in 0x202A..0x202E || cp in 0x2066..0x2069 || cp == 0xFEFF
            if (isBidi || Character.getType(cp) == Character.CONTROL.toInt()) continue
            sb.appendCodePoint(cp)
        }
        val collapsed = sb.toString().trim().split(Regex("\\s+")).filter { it.isNotEmpty() }.joinToString(" ")
        return collapsed.ifEmpty { fallback }
    }

    private fun describeShare(s: Identity.Share, hints: Hints): Card {
        val name = sanitizeSigningLabel(s.granteeLabel, s.personOwnerId)
        val (role, why) = when (s.role) {
            Identity.ShareRole.SHARE_ROLE_COLLABORATOR -> kitL("Role: collaborator — each message waits for you to send it") to
                kitL("Once approved, they can read this session in full, as it goes, and write messages to its agent. Each message waits until you send it; nothing runs before. You can change this or stop sharing at any time.")
            Identity.ShareRole.SHARE_ROLE_COLLABORATOR_DIRECT -> kitL("Role: collaborator — messages run at once") to
                kitL("Once approved, they can read this session in full, as it goes, and send messages that your agent runs at once on this machine, with your model account and this machine’s access. They can’t approve permissions or change settings. You can change this or stop sharing at any time.")
            else -> kitL("Role: observer (read only)") to
                kitL("Once approved, they can read this session in full, as it goes: the conversation, command output and code changes. They can’t send messages or change anything. You can stop sharing at any time.")
        }
        val lines = mutableListOf(role)
        if (s.hasNotBefore()) lines += kitL("Not before: %@", Formats.dateTime(s.notBefore.seconds))
        if (s.hasExpiresAt()) lines += kitL("Expires: %@", Formats.dateTime(s.expiresAt.seconds))
        // A later version of a share changes it: its role, for one (docs/collaboration-collaborator.md §5).
        val title = if (s.version > 1) kitL("Change sharing with “%@”", name) else kitL("Share a session with “%@”", name)
        return Card(SHARE, title = title, who = "", lines = lines,
            rows = listOf(CardRow(CardRow.Kind.Machine, hints.machineNames[s.machineId] ?: s.machineId)),
            why = why,
            warning = kitL("Approve only if you know this person."),
            ids = listOf(kitL("Person: %@", s.personOwnerId), kitL("Session: %@", s.sessionId), kitL("Machine ID: %@", s.machineId)))
    }

    private fun describeGrant(g: Identity.Grant, hints: Hints, reissue: Boolean): Card {
        val type = GRANT
        val name = g.clientLabel
        val projects = scope(g.projectIdsList)
        val machines = machineScope(g.machineIdsList, hints)
        val agents = scope(g.agentsList.map(::codingAgentTitle))
        val whenText = Formats.dateTime(g.expiresAt.seconds)
        val day = Formats.date(g.expiresAt.seconds)
        val fullWarning = kitL("Full trust: on the chosen machines, this personal agent can do anything you can, including reading credentials and accessing the network.")
        val id = kitL("Fingerprint: %@", fingerprint(g.clientPublicKey.toByteArray()))
        // Limits beyond the defaults are part of the scope too.
        val limits = mutableListOf<String>()
        if (g.taskVisibility == Identity.TaskVisibility.TASK_VISIBILITY_ALL) limits += kitL("Can also see other personal agents’ tasks in these projects")
        if (g.maxConcurrentSessions > 0) limits += kitL("Tasks at once: up to %lld", g.maxConcurrentSessions)
        when (g.maxRuntimeMode) {
            Identity.RuntimeMode.RUNTIME_MODE_SUPERVISED -> limits += kitL("Autonomy limit: %@", kitL("Ask before each file change and command"))
            Identity.RuntimeMode.RUNTIME_MODE_AUTO_EDITS -> limits += kitL("Autonomy limit: %@", kitL("Change files without asking; ask before other commands"))
            Identity.RuntimeMode.RUNTIME_MODE_AUTO -> limits += kitL("Autonomy limit: %@", kitL("Change files and run routine checks without asking"))
            Identity.RuntimeMode.RUNTIME_MODE_FULL_ACCESS -> limits += kitL("Autonomy limit: %@", kitL("Full access: ask before nothing"))
            else -> {}
        }
        val rows = mutableListOf(CardRow(CardRow.Kind.Project, projects), CardRow(CardRow.Kind.CodingAgent, agents), CardRow(CardRow.Kind.Expires, kitL("Until %@", day)))
        if (!isAll(g.machineIdsList)) rows.add(1, CardRow(CardRow.Kind.Machine, machines))
        rows += limits.map { CardRow(CardRow.Kind.Extra, it) }
        // An MCP connection: a server holds this agent's key for a remote app.
        val custodian = runCatching { URI(g.custodian).host }.getOrNull() ?: g.custodian
        var custody = emptyList<String>()
        if (custodian.isNotEmpty()) {
            custody = listOf(kitL("Connects through %@, which holds its key", custodian))
            rows += CardRow(CardRow.Kind.Extra, custody[0])
        }
        // Her's own grant: she becomes one of the owner's agents, on the machine she runs on, whose core keeps her key.
        if (g.herMachineId.isNotEmpty()) {
            val her = hints.machineNames[g.herMachineId] ?: g.herMachineId.take(12)
            val noExpiry = g.expiresAt.seconds == 253_402_300_799L
            val until = if (noExpiry) kitL("Doesn’t expire") else kitL("Until %@", day)
            rows[rows.indexOfFirst { it.kind == CardRow.Kind.Expires }] = CardRow(CardRow.Kind.Expires, until)
            return Card(type, title = kitL("Let Her on %@ use your computers", her), who = "",
                lines = listOf(kitL("Projects it can use: %@", projects), kitL("On these machines: %@", machines), kitL("Coding agents it can run: %@", agents)) + limits +
                    listOf(if (noExpiry) until else kitL("Expires: %@", whenText), id),
                rows = rows,
                why = kitL("Her becomes one of your agents: she can start coding agents in your projects, read their tasks and answer them. It ends when you turn Her off there."),
                warning = kitL("Full trust: on these machines, a coding agent she starts can do anything you can."))
        }
        if (g.version <= 1) {
            return Card(type, title = kitL("Approve “%@” to connect to your computer", name), who = "",
                code = verificationCode(Identity.PairingKind.PAIRING_KIND_CLIENT, g.clientPublicKey.toByteArray(), g.ownerId),
                lines = listOf(kitL("Personal agent “%@” (%@)", name, id), kitL("Projects it can use: %@", projects), kitL("On these machines: %@", machines),
                    kitL("Coding agents it can run: %@", agents)) + limits + custody + listOf(kitL("Expires: %@", whenText), fullWarning),
                rows = rows,
                why = if (custodian.isEmpty()) kitL("Uses your owner key to issue it an end-to-end connection grant, which you can revoke at any time.")
                else kitL("Uses your owner key to issue it a connection grant, which you can revoke at any time. %@ holds this agent’s key: it can act as the agent within this access, and sees the tasks it reaches.", custodian),
                warning = kitL("Full trust: in the chosen projects, it can do anything you can."))
        }
        val cur = hints.clients[g.grantId]
        val was = cur?.let { Triple(scope(it.spec.projectIdsList), machineScope(it.spec.machineIdsList, hints), scope(it.spec.agentsList.map(::codingAgentTitle))) }
        if (reissue && was != null && was.first == projects && was.second == machines && was.third == agents) {
            return Card(type, title = kitL("Reissue the grant of “%@”", name), who = kitL("Personal agent “%@” (%@)", name, id),
                lines = listOf(kitL("Same access: %@; %@; expires %@", projects, agents, whenText)) + limits + listOf(kitL("Version %lld", g.version)),
                why = on({ kitL("Once approved, it keeps the same access, now signed by this Mac; the old version stops working.") },
                    { kitL("Once approved, it keeps the same access, now signed by this iPhone; the old version stops working.") }))
        }
        val lines = mutableListOf<String>()
        if (cur != null && was != null) {
            if (was.first != projects) lines += kitL("Projects: %@ → %@", was.first, projects)
            if (was.second != machines) lines += kitL("Machines: %@ → %@", was.second, machines)
            if (was.third != agents) lines += kitL("Coding agents: %@ → %@", was.third, agents)
            lines += limits
            val before = Formats.dateTime(cur.expiresAt.seconds)
            lines += kitL("Expires: %@ (before the change: %@)", whenText, before)
            if (lines.size == 1) lines.add(0, kitL("Projects, machines and coding agents stay the same; only the expiry changes."))
            lines += kitL("(What applies before the change comes from Hermesh’s current list; what applies after it comes from what will be signed.)")
        } else {
            lines += listOf(kitL("New settings:"), kitL("Projects: %@", projects), kitL("Machines: %@", machines), kitL("Coding agents: %@", agents)) + limits +
                listOf(kitL("Expires: %@", whenText), kitL("(Hermesh has no record of its settings before the change, so they can’t be compared.)"))
        }
        return Card(type, title = kitL("Change the access of personal agent “%@”", name), who = kitL("Personal agent “%@” (%@)", name, id), lines = lines,
            why = kitL("Once approved, the new settings take effect at once (version %lld) and the old ones stop working; from then on it can act only within the new settings.", g.version),
            warning = fullWarning)
    }

    private fun describeAdmin(c: Identity.AdminCommand, hints: Hints): Card {
        val type = ADMIN_COMMAND
        val target = machineLabel(c.targetMachineId, hints)
        val who = kitL("Your owner key, instructing %@", target)
        return when (c.commandCase) {
            Identity.AdminCommand.CommandCase.ADD_PROJECT -> {
                val p = c.addProject
                val mode = when (p.workspace) {
                    Identity.Workspace.WORKSPACE_IN_PLACE -> kitL("In place: agents change the files in this directory directly")
                    Identity.Workspace.WORKSPACE_WORKTREE -> kitL("A separate git worktree for each task; the directory itself is left alone")
                    Identity.Workspace.WORKSPACE_UNSPECIFIED -> kitL("Separate worktrees for git repositories; other directories in place")
                    else -> throw Refusal.Unsupported(type)
                }
                val lines = mutableListOf(kitL("Project: %@", p.projectId), kitL("Directory: %@", p.path), kitL("Workspace: %@", mode))
                if (p.defaultBaseRef.isNotEmpty()) lines += kitL("Base branch: %@", p.defaultBaseRef)
                if (p.description.isNotEmpty()) lines += kitL("Description: %@", p.description)
                Card(type, title = kitL("Add project “%@” to %@", p.projectId, target), who = who, lines = lines,
                    why = kitL("Once approved, the machine registers the directory as a project, where personal agents with access can start tasks and read and write files."))
            }
            Identity.AdminCommand.CommandCase.SET_PROJECT_GROUP -> {
                val g = c.setProjectGroup
                val lines = mutableListOf(kitL("Repositories: %@", list(g.membersList.map { it.projectId })))
                if (g.rootPath.isNotEmpty()) lines += kitL("Root folder: %@", g.rootPath)
                val off = g.membersList.filter { it.offByDefault }.map { it.projectId }
                if (off.isNotEmpty()) lines += kitL("Left out of new sessions: %@", list(off))
                if (g.description.isNotEmpty()) lines += kitL("Description: %@", g.description)
                Card(type, title = kitL("Set up project group “%@” on %@", g.projectId, target), who = who, lines = lines,
                    why = kitL("Once approved, new sessions in this project group work in these repositories together; the repositories themselves are not changed."))
            }
            Identity.AdminCommand.CommandCase.REMOVE_PROJECT -> Card(type, title = kitL("Remove project “%@” from %@", c.removeProject.projectId, target), who = who,
                lines = listOf(kitL("Project: %@", c.removeProject.projectId)),
                why = kitL("Once approved, agents can no longer start tasks in this project; the files in the directory are not deleted."))
            Identity.AdminCommand.CommandCase.SET_PAUSED -> if (c.setPaused.paused)
                Card(type, title = kitL("Pause %@", target), who = who, lines = emptyList(), why = kitL("Once approved, the machine accepts no new tasks until you resume it, which you can do at any time."))
            else Card(type, title = kitL("Resume %@", target), who = who, lines = emptyList(), why = kitL("Once approved, the machine accepts new tasks again."))
            Identity.AdminCommand.CommandCase.SET_WORKSPACE_POLICY -> if (c.setWorkspacePolicy.autoRelease)
                Card(type, title = kitL("Release idle worktrees on %@ automatically", target), who = who, lines = emptyList(),
                    why = kitL("Once approved, tasks’ worktrees idle for 7 days with no local changes are deleted there; their branches stay."))
            else Card(type, title = kitL("Stop releasing idle worktrees on %@", target), who = who, lines = emptyList(), why = kitL("Once approved, worktrees stay until released by hand."))
            Identity.AdminCommand.CommandCase.SET_SCREEN_POLICY -> if (c.setScreenPolicy.enabled)
                Card(type, title = kitL("Turn on Remote Desktop for %@", target), who = who, lines = emptyList(), why = kitL("Your trusted devices can see and operate its screen."))
            else Card(type, title = kitL("Turn off Remote Desktop for %@", target), who = who, lines = emptyList(), why = kitL("No device can see or operate its screen until you turn it on again."))
            Identity.AdminCommand.CommandCase.OPEN_SCREEN -> Card(type, title = kitL("Control %@ with Remote Desktop", target), who = who, lines = emptyList(),
                why = kitL("Opens a live view of its screen on this computer and lets you operate it."))
            Identity.AdminCommand.CommandCase.SET_NAME -> Card(type, title = kitL("Rename %@ to “%@”", target, c.setName.name), who = who, lines = emptyList(),
                why = kitL("The machine takes the new name; its projects and access stay the same."))
            Identity.AdminCommand.CommandCase.MAINTAIN_PROVIDER -> {
                val op = c.maintainProvider
                val agent = codingAgentTitle(op.provider)
                val title = when (op.action) {
                    "install" -> kitL("Install %@ on %@", agent, target)
                    "update" -> kitL("Update %@ on %@", agent, target)
                    "verify" -> kitL("Verify %@ on %@", agent, target)
                    "enable_auto" -> kitL("Enable automatic updates for %@ on %@", agent, target)
                    "disable_auto" -> kitL("Disable automatic updates for %@ on %@", agent, target)
                    "cancel" -> kitL("Cancel maintenance of %@ on %@", agent, target)
                    else -> throw Refusal.Unsupported(type)
                }
                Card(type, title = title, who = who, lines = if (op.targetVersion.isEmpty()) emptyList() else listOf(op.targetVersion),
                    why = kitL("Hermesh runs this operation as the machine’s user."))
            }
            Identity.AdminCommand.CommandCase.SET_AGENT_DEFAULTS -> {
                val d = c.setAgentDefaults
                val agent = codingAgentTitle(d.agent)
                val same = kitL("Same as %@", agent)
                val lines = mutableListOf(kitL("Model: %@", d.model.ifEmpty { same }), kitL("Reasoning effort: %@", d.effort.ifEmpty { same }))
                when (d.speed) {
                    Identity.AgentSpeed.AGENT_SPEED_UNSPECIFIED -> if (d.agent == "codex") lines += kitL("Speed: %@", same)
                    Identity.AgentSpeed.AGENT_SPEED_STANDARD -> lines += kitL("Speed: %@", kitL("Standard"))
                    Identity.AgentSpeed.AGENT_SPEED_FAST -> lines += kitL("Speed: %@", kitL("Fast"))
                    else -> throw Refusal.Unsupported(type)
                }
                Card(type, title = kitL("Set the model %@ runs with on %@", agent, target), who = who, lines = lines,
                    why = kitL("Once approved, its tasks there that name no model run with these; the agent’s own configuration is not changed."))
            }
            Identity.AdminCommand.CommandCase.SET_AGENT_ENABLED -> {
                val agent = codingAgentTitle(c.setAgentEnabled.agent)
                if (c.setAgentEnabled.enabled) Card(type, title = kitL("Enable %@ on %@", agent, target), who = who, lines = emptyList(),
                    why = kitL("It becomes available again in model pickers, mesh, MCP, and CLI."))
                else Card(type, title = kitL("Disable %@ on %@", agent, target), who = who, lines = emptyList(),
                    why = kitL("It is hidden from model pickers, mesh, MCP, and CLI, and refused for new tasks."))
            }
            Identity.AdminCommand.CommandCase.SET_NETWORK_PROXY -> {
                val p = c.setNetworkProxy
                val scope = if (p.agent.isEmpty()) target else kitL("%@ on %@", codingAgentTitle(p.agent), target)
                val mode = when (p.config.mode) {
                    Identity.ProxyMode.PROXY_MODE_UNSPECIFIED, Identity.ProxyMode.PROXY_MODE_SYSTEM -> kitL("System proxy")
                    Identity.ProxyMode.PROXY_MODE_CUSTOM -> kitL("Custom proxy")
                    Identity.ProxyMode.PROXY_MODE_DIRECT -> kitL("Direct connection")
                    else -> throw Refusal.Unsupported(type)
                }
                val lines = if (p.config.url.isNotEmpty()) listOf(kitL("Proxy: %@", p.config.url)) else emptyList()
                Card(type, title = kitL("Update network proxy for %@ (%@)", scope, mode), who = who, lines = lines, why = "")
            }
            Identity.AdminCommand.CommandCase.SET_HER -> {
                val h = c.setHer
                if (h.enabled && h.erase) throw Refusal.Unsupported(type)
                when {
                    h.erase -> Card(type, title = kitL("Turn Her off for %@ and erase her data", target), who = who, lines = emptyList(),
                        why = kitL("Once approved, Her stops on the machine, and her assistants, conversations, memory, routines, files, connectors and model logins there are deleted. This can’t be undone."))
                    h.enabled -> Card(type, title = kitL("Turn Her on for %@", target), who = who, lines = emptyList(),
                        why = kitL("Once approved, Her runs on the machine as its user and keeps her conversations, settings and logins there. Her assistants can read and write files, run commands and reach the internet on it; new ones ask before risky steps."))
                    else -> Card(type, title = kitL("Turn Her off for %@", target), who = who, lines = emptyList(),
                        why = kitL("Once approved, Her stops on the machine; her conversations, settings and logins stay there."))
                }
            }
            Identity.AdminCommand.CommandCase.SET_HER_ASSISTANT_MODE -> {
                val m = c.setHerAssistantMode
                val mode = when (m.permissionMode) {
                    "manual" -> kitL("Ask before each file change and command")
                    "accept-edits" -> kitL("Change files without asking; ask before other commands")
                    "auto" -> kitL("Change files and run routine checks without asking")
                    "bypass-permissions" -> kitL("Full access: ask before nothing")
                    else -> throw Refusal.Unsupported(type)
                }
                val lines = listOf(kitL("Assistant ID: %@", m.botId), kitL("Approval mode: %@", mode))
                if (m.permissionMode != "bypass-permissions") Card(type, title = kitL("Set how an assistant of Her acts on %@", target), who = who, lines = lines,
                    why = kitL("Once approved, the assistant works in this approval mode from its next step."))
                else Card(type, title = kitL("Give an assistant of Her full access on %@", target), who = who, lines = lines,
                    why = kitL("Once approved, it runs any command and changes any file on the machine without asking, protected paths included; only deny rules and deleting a critical path still stop it."),
                    warning = kitL("What it reads, such as web pages and messages, can steer it. Approve only if you accept that."))
            }
            Identity.AdminCommand.CommandCase.SET_HER_COMMAND_CONNECTOR -> {
                val k = c.setHerCommandConnector
                if (k.remove) Card(type, title = kitL("Remove Her’s connector “%@” from %@", k.name, target), who = who, lines = emptyList(),
                    why = kitL("Once approved, Her no longer starts it on the machine."))
                else {
                    val command = (listOf(k.command) + k.argsList).joinToString(" ") { quoted(it) }
                    val env = k.envMap.keys.sorted().map { kitL("Environment: %@=%@", quoted(it), quoted(k.envMap[it] ?: "")) }
                    Card(type, title = kitL("Let Her start connector “%@” on %@", k.name, target), who = who,
                        lines = listOf(kitL("Command: %@", command)) + env,
                        why = kitL("Once approved, Her runs this command on the machine as its user whenever her assistants use the connector. It can do anything that user can: read and change files, run programs and reach the network."),
                        warning = kitL("Approve only if you know this command and trust where it comes from."))
                }
            }
            Identity.AdminCommand.CommandCase.CREATE_FOLDER -> {
                val f = c.createFolder
                val lines = mutableListOf(kitL("In: %@", f.parent.ifEmpty { "~" }))
                if (f.gitInit) lines += kitL("A git repository with one empty commit")
                Card(type, title = kitL("Create folder “%@” on %@", f.name, target), who = who, lines = lines,
                    why = kitL("Once approved, the machine makes the empty folder, for a project."))
            }
            Identity.AdminCommand.CommandCase.SET_MAX_RUNTIME_MODE -> {
                val mode = when (c.setMaxRuntimeMode.mode) {
                    Identity.RuntimeMode.RUNTIME_MODE_UNSPECIFIED -> return Card(type, title = kitL("Lift the permission limit of %@", target), who = who, lines = emptyList(),
                        why = kitL("Once approved, its threads run as their grants and you allow."))
                    Identity.RuntimeMode.RUNTIME_MODE_SUPERVISED -> kitL("Ask before each file change and command")
                    Identity.RuntimeMode.RUNTIME_MODE_AUTO_EDITS -> kitL("Change files without asking; ask before other commands")
                    Identity.RuntimeMode.RUNTIME_MODE_AUTO -> kitL("Change files and run routine checks without asking")
                    Identity.RuntimeMode.RUNTIME_MODE_FULL_ACCESS -> kitL("Full access: ask before nothing")
                    else -> throw Refusal.Unsupported(type)
                }
                Card(type, title = kitL("Limit what threads may do on %@", target), who = who, lines = listOf(kitL("At most: %@", mode)),
                    why = kitL("Once approved, whoever starts them, its threads ask before anything beyond this."))
            }
            Identity.AdminCommand.CommandCase.UPDATE_MACHINE -> Card(type, title = kitL("Update Hermesh on %@", target), who = who, lines = emptyList(),
                why = kitL("Downloads and installs the latest signed Hermesh release on this environment."))
            else -> throw Refusal.Unsupported(type)
        }
    }

    /** s as a shell shows it: quoted, what doesn't show escaped, when it is empty or holds spaces, quotes or the unseen. */
    fun quoted(s: String): String {
        fun unseen(c: Int) = when (Character.getType(c).toByte()) {
            Character.CONTROL, Character.FORMAT, Character.PRIVATE_USE, Character.SURROGATE, Character.UNASSIGNED,
            Character.LINE_SEPARATOR, Character.PARAGRAPH_SEPARATOR, Character.SPACE_SEPARATOR -> true
            else -> false
        }
        if (s.isNotEmpty() && s.codePoints().noneMatch { unseen(it) || it == '"'.code || it == '\''.code || it == '\\'.code }) return s
        val out = StringBuilder("\"")
        s.codePoints().forEach { c ->
            when (c) {
                '"'.code -> out.append("\\\"")
                '\\'.code -> out.append("\\\\")
                '\n'.code -> out.append("\\n")
                '\t'.code -> out.append("\\t")
                '\r'.code -> out.append("\\r")
                ' '.code -> out.append(' ')
                else -> if (unseen(c)) out.append("\\u{${Integer.toHexString(c)}}") else out.appendCodePoint(c)
            }
        }
        return out.append('"').toString()
    }

    /** The two digits to show after signing a root cert that adds a device, or a machine cert of a machine that asked. */
    data class JoinMatch(val label: String?, val digits: String, val machine: Boolean)

    fun joinMatchCode(r: SigningRequest, hints: Hints): JoinMatch? {
        if (r.type == MACHINE_CERT) return if (r.showMatch) JoinMatch(null, joinMatch(r.body.toByteArray()), true) else null
        if (r.type != ROOT_CERT || r.invited) return null
        val c = runCatching { strict(r, Identity.RootCert.parser()) }.getOrNull() ?: return null
        if (c.version <= 1) return null
        val devices = hints.devices ?: return JoinMatch(null, joinMatch(r.body.toByteArray()), false)
        val added = c.rootKeysList.firstOrNull { devices[keyId(it.publicKey.toByteArray())] == null } ?: return null
        return JoinMatch(added.label, joinMatch(r.body.toByteArray()), false)
    }

    /** The authentication prompt: short, says what is being approved, from the cards (so from the signed bytes). */
    fun reason(cards: List<Card>, caller: CallerInfo, reissue: Boolean, firstSetup: Boolean = false): String {
        var first = cards[0].title
        cards[0].code?.let { first = kitL("%@ (verification code %@)", first, it) }
        val text = when {
            firstSetup -> kitL("Create your owner key")
            reissue -> kitL("%@, and reissue the credentials it signed (%lld)", first, cards.size - 1)
            cards.size == 1 -> first
            else -> kitL("%@ (1 of %lld)", first, cards.size)
        }
        val program = caller.program ?: return text
        return kitL("%@ requests: %@", program.ifEmpty { kitL("Unknown program") }, text)
    }

    private fun machineLabel(id: String, hints: Hints) =
        hints.machineNames[id]?.let { kitL("machine “%@”", it) } ?: kitL("machine %@…", id.take(12))

    private fun machineScope(ids: List<String>, hints: Hints) = scope(ids.map { if (it == "*") it else hints.machineNames[it] ?: it.take(12) })

    fun scope(ids: List<String>) = if (isAll(ids)) kitL("All") else list(ids)

    /** A scope of ids that names everything. */
    fun isAll(ids: List<String>) = ids.contains("*") || ids.isEmpty()

    /** Items joined the way this language lists them. */
    fun list(items: List<String>) = items.joinToString(kitL(", "))

    /** Matches identity.VerificationCode: binds the requester's key to this owner. */
    fun verificationCode(kind: Identity.PairingKind, spki: ByteArray, ownerId: String): String {
        val d = "hermesh-enroll-v1\u0000".toByteArray() + byteArrayOf(kind.number.toByte()) + spki + ownerId.toByteArray()
        val c = Base32.encode(sha256(d), Base32.CROCKFORD).take(12)
        return "${c.substring(0, 4)}-${c.substring(4, 8)}-${c.substring(8, 12)}"
    }

    /** Matches identity.JoinMatchCode: the two digits to type on a device that joined, from the cert admitting it. */
    fun joinMatch(certBody: ByteArray): String {
        val h = sha256("hermesh-join-match-v1\u0000".toByteArray() + certBody)
        return "%02d".format(((h[0].toInt() and 0xff) shl 8 or (h[1].toInt() and 0xff)) % 100)
    }

    /** Matches identity.Fingerprint: lowercase base32 of SHA-256(SPKI). */
    fun keyId(spki: ByteArray) = Base32.encode(sha256(spki)).lowercase()

    /** Matches identity.ShortFingerprint: base32(sha256(spki))[:8], split. */
    fun fingerprint(spki: ByteArray): String {
        val b = keyId(spki)
        return "${b.take(4)} ${b.drop(4).take(4)}"
    }

    fun sha256(d: ByteArray): ByteArray = MessageDigest.getInstance("SHA-256").digest(d)
}

/** Coding agents by the id a grant names. */
fun codingAgentTitle(name: String) = when (name) {
    "claude" -> "Claude Code"
    "codex" -> "Codex"
    "gemini" -> "Gemini CLI"
    "antigravity" -> "Antigravity"
    "cursor" -> "Cursor"
    "copilot" -> "Copilot CLI"
    "opencode" -> "OpenCode"
    "qwen" -> "Qwen Code"
    "goose" -> "Goose"
    "omp" -> "OMP"
    "auggie" -> "Augment"
    "kimi" -> "Kimi"
    "kiro" -> "Kiro"
    "qoder" -> "Qoder"
    "qoder-cn" -> "Qoder CN"
    "deepseek" -> "DeepSeek Harness"
    "codebuddy" -> "CodeBuddy Code"
    "minimax" -> "MiniMax Code"
    "grok" -> "Grok"
    else -> name
}

object Base32 {
    const val STANDARD = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
    const val CROCKFORD = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

    fun encode(data: ByteArray, alphabet: String = STANDARD): String {
        val out = StringBuilder()
        var buffer = 0
        var bits = 0
        for (b in data) {
            buffer = (buffer shl 8) or (b.toInt() and 0xff)
            bits += 8
            while (bits >= 5) {
                out.append(alphabet[(buffer shr (bits - 5)) and 31])
                bits -= 5
            }
            buffer = buffer and ((1 shl bits) - 1)
        }
        if (bits > 0) out.append(alphabet[(buffer shl (5 - bits)) and 31])
        return out.toString()
    }
}

/** A ByteString's bytes compared with an array. */
internal fun ByteString.sameAs(b: ByteArray) = toByteArray().contentEquals(b)
