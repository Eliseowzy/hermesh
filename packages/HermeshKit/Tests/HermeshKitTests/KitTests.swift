import CryptoKit
import Foundation
import HermeshProto
import SwiftProtobuf
import Testing
@testable import HermeshKit

/// A strings file by locale: English key → localized text.
private func kitStrings(_ locale: String) throws -> [String: String] {
    let url = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        .appendingPathComponent("Sources/HermeshKit/Resources/\(locale).lproj/Localizable.strings")
    return try #require(PropertyListSerialization.propertyList(from: Data(contentsOf: url), format: nil) as? [String: String])
}

private func chinese() throws -> [String: String] { try kitStrings("zh-Hans") }

private func specifiers(_ s: String) -> [String] {
    s.matches(of: #/%(?:\d+\$)?(@|lld)/#).map { String($0.output.1) }.sorted()
}

@Test func everyStringHasAChineseTranslation() throws {
    let entries = try chinese()
    #expect(!entries.isEmpty)
    for locale in ["zh-Hans", "ja", "ko", "de"] {
        let localized = try kitStrings(locale)
        #expect(Set(localized.keys) == Set(entries.keys), "\(locale)")
        for (key, text) in localized {
            #expect(!text.isEmpty, "\(locale): \(key)")
            #expect(specifiers(text) == specifiers(key), "\(locale): \(key)")
        }
    }
}

@Test func everyMacStringHasItsIPhoneWording() throws {
    for locale in ["zh-Hans", "ja", "ko", "de"] {
        let entries = try kitStrings(locale)
        for key in entries.keys where key.contains("this Mac") && !key.contains("agents on this Mac") && !key.contains("Share the agents") {
            let iPhone = key.replacingOccurrences(of: "Mac", with: "iPhone").replacingOccurrences(of: "Touch ID", with: "Face ID")
            #expect(entries[iPhone] != nil, "\(locale): \(iPhone)")
        }
    }
}

private func request<M: SwiftProtobuf.Message>(_ m: M) -> SigningRequest {
    var r = SigningRequest()
    r.type = M.protoMessageName
    r.body = try! m.serializedBytes()
    r.message = SigningPreview.signingInput(type: r.type, body: r.body)
    return r
}

/// The tests that set SigningPreview.device, which the whole process shares: one at a time.
@Suite(.serialized) struct SigningPreviewDevice {}

extension SigningPreviewDevice {
    @Test func theIPhoneSaysIPhone() throws {
        var p = Hermesh_Identity_V1_PairingRequest()
        p.kind = .device
        p.subjectPublicKey = Data("key".utf8)
        p.ownerID = "o_x"
        defer { SigningPreview.device = .mac }
        SigningPreview.device = .mac
        #expect(try SigningPreview.card(request(p)).title == "Add this Mac to your Hermesh")
        SigningPreview.device = .iPhone
        #expect(try SigningPreview.card(request(p)).title == "Add this iPhone to your Hermesh")
        #expect(SigningPreview.firstSetupSummary.contains("Face ID"))
    }
}

private func localizedKitBundle(_ locale: String) throws -> Bundle {
    let bundle = HermeshKitResources.bundle
    let lang = try #require(bundle.localizations.first { $0.lowercased() == locale.lowercased() })
    let path = try #require(bundle.path(forResource: lang, ofType: "lproj"))
    return try #require(Bundle(path: path))
}

@Test func theBundleHasTheChineseStrings() throws {
    let zh = try localizedKitBundle("zh-Hans")
    #expect(String(format: zh.localizedString(forKey: "Approve “%@” to connect to your computer", value: nil, table: nil), "bot") == "批准「bot」连接你的电脑")
    #expect(zh.localizedString(forKey: "Add this iPhone to your Hermesh", value: nil, table: nil) == "让这台 iPhone 加入你的 Hermesh")

    let ja = try localizedKitBundle("ja")
    #expect(String(format: ja.localizedString(forKey: "Approve “%@” to connect to your computer", value: nil, table: nil), "bot") == "「bot」のコンピュータへの接続を承認")
    #expect(ja.localizedString(forKey: "Add this iPhone to your Hermesh", value: nil, table: nil) == "このiPhoneをHermeshに追加")

    let ko = try localizedKitBundle("ko")
    #expect(String(format: ko.localizedString(forKey: "Approve “%@” to connect to your computer", value: nil, table: nil), "bot") == "컴퓨터에 ‘bot’ 연결 승인")
    #expect(ko.localizedString(forKey: "Add this iPhone to your Hermesh", value: nil, table: nil) == "이 iPhone을 Hermesh에 추가")

    let de = try localizedKitBundle("de")
    #expect(String(format: de.localizedString(forKey: "Approve “%@” to connect to your computer", value: nil, table: nil), "bot") == "Verbindung von „bot“ mit deinem Computer genehmigen")
    #expect(de.localizedString(forKey: "Add this iPhone to your Hermesh", value: nil, table: nil) == "Dieses iPhone zu deinem Hermesh hinzufügen")
}

@Test func errorsComeFromTheConnectBody() {
    let e = LocalAPI.parseError(Data(#"{"code":"not_found","message":"gone"}"#.utf8), status: 404, headers: [:])
    #expect(e.code == "not_found" && e.message == "gone")
    #expect(LocalAPI.parseError(Data("x".utf8), status: 502, headers: [:]).code == "http_502")
}

/// What a machine older than this app lacks reads as that, whatever the transport said
/// (docs/version-skew.md §6.3); its code stays, for the screens that act on it.
@Test func unimplementedSaysTheMachineNeedsAnUpdate() throws {
    let e = LocalAPI.parseError(Data(#"{"code":"unimplemented","message":"her's \"bots/memory\" is not open to the owner's devices"}"#.utf8), status: 501, headers: [:])
    #expect(e.code == "unimplemented" && e.message == APIError.needsUpdateText)
    #expect(LocalAPI.parseError(Data(#"{"code":"permission_denied","message":"no"}"#.utf8), status: 403, headers: [:]).message == "no")
    let key = "Hermesh on that computer is older and doesn’t have this yet. Update Hermesh there, then try again."
    #expect(try localizedKitBundle("zh-Hans").localizedString(forKey: key, value: nil, table: nil).hasPrefix("那台电脑上的 Hermesh 版本较旧"))
    #expect(try localizedKitBundle("ja").localizedString(forKey: key, value: nil, table: nil).hasPrefix("そのコンピュータのHermeshはバージョンが古いため"))
    #expect(try localizedKitBundle("ko").localizedString(forKey: key, value: nil, table: nil).hasPrefix("해당 컴퓨터의 Hermesh 버전이 오래되어"))
    #expect(try localizedKitBundle("de").localizedString(forKey: key, value: nil, table: nil).hasPrefix("Auf diesem Computer läuft eine ältere Version von Hermesh"))
}

/// A notice Go sealed (identity.SealNotice) opens here: the same HPKE suite on both sides.
@Test func aNoticeSealedInGoOpens() throws {
    func hex(_ s: String) -> Data {
        Data(stride(from: 0, to: s.count, by: 2).map { i in UInt8(s[s.index(s.startIndex, offsetBy: i) ..< s.index(s.startIndex, offsetBy: i + 2)], radix: 16)! })
    }
    let key = try Curve25519.KeyAgreement.PrivateKey(rawRepresentation: hex("e9a02f20d8bc86953f80f7bba05ab60bf736c5d7cc74bba86a7ef7672d2c2370"))
    let sealed = hex("dbc8510e4f35c4fbdaac8c74445d34ab2ac75dce8edf8f0bb366045bb2a4f069590d84200a8a738ae79065f6af1cd0c502b3134c1792cf640fb1f1fccd34d0dfae2177c644bc5bf76b85")
    let n = try NoticeKey.open(sealed, with: key)
    #expect(n.kind == "question" && n.title == "选颜色" && n.sessionID == "s_1")
    var tampered = sealed
    tampered[tampered.count - 1] ^= 1
    #expect(throws: (any Error).self) { try NoticeKey.open(tampered, with: key) }
}

@Test func anEraseOrderSaysWhatItErases() throws {
    var e = Hermesh_Identity_V1_EraseOrder()
    e.ownerID = "o_x"
    e.eraseID = "e1"
    let c = try SigningPreview.card(request(e))
    #expect(c.title == "Erase everything in your Hermesh")
    #expect(c.why.contains("can’t be undone") && c.warning != nil)
    #expect(c.ids == ["Owner identity ID: o_x", "Erase ID: e1"])
}

/// An admin command for machine m_1, marshaled as hermeshd does (a map's
/// entries sorted by key).
private func admin(_ build: (inout Hermesh_Identity_V1_AdminCommand) -> Void) -> SigningRequest {
    var a = Hermesh_Identity_V1_AdminCommand()
    a.ownerID = "o_x"
    a.targetMachineID = "m_1"
    build(&a)
    var options = BinaryEncodingOptions()
    options.useDeterministicOrdering = true
    var r = SigningRequest()
    r.type = SigningPreview.adminCommand
    r.body = try! a.serializedBytes(options: options)
    r.message = SigningPreview.signingInput(type: r.type, body: r.body)
    return r
}

/// Her's commands say what they let Her do on the machine: full access is
/// warned, a connector shows its command as it will run and its
/// environment, sorted; an approval mode this version doesn't know is
/// refused.
@Test func herCommands() throws {
    let hints = SigningPreview.Hints(machineNames: ["m_1": "box"])
    #expect(try SigningPreview.card(admin { $0.setHer.enabled = true }, hints).title == "Turn Her on for machine “box”")
    #expect(try SigningPreview.card(admin { $0.setHer = .init() }, hints).title == "Turn Her off for machine “box”")
    #expect(try SigningPreview.card(admin { $0.setHer.erase = true }, hints).title == "Turn Her off for machine “box” and erase her data")
    #expect(throws: Refusal.unsupported(SigningPreview.adminCommand)) { try SigningPreview.card(admin { $0.setHer.enabled = true; $0.setHer.erase = true }, hints) }
    let full = try SigningPreview.card(admin {
        $0.setHerAssistantMode.botID = "b1"
        $0.setHerAssistantMode.permissionMode = "bypass-permissions"
    }, hints)
    #expect(full.title == "Give an assistant of Her full access on machine “box”")
    #expect(full.warning != nil && full.lines.contains("Assistant ID: b1"))
    let asks = try SigningPreview.card(admin { $0.setHerAssistantMode.permissionMode = "accept-edits" }, hints)
    #expect(asks.warning == nil && asks.lines.contains("Approval mode: Change files without asking; ask before other commands"))
    let autoCard = try SigningPreview.card(admin { $0.setHerAssistantMode.permissionMode = "auto" }, hints)
    #expect(autoCard.warning == nil && autoCard.lines.contains("Approval mode: Change files and run routine checks without asking"))
    #expect(throws: Refusal.unsupported(SigningPreview.adminCommand)) {
        try SigningPreview.card(admin { $0.setHerAssistantMode.permissionMode = "yolo" })
    }
    let connector = try SigningPreview.card(admin {
        $0.setHerCommandConnector.name = "files"
        $0.setHerCommandConnector.command = "npx"
        $0.setHerCommandConnector.args = ["-y", "my server"]
        $0.setHerCommandConnector.env = ["B": "2", "A": "line\nbreak", "C": "3"]
    }, hints)
    #expect(connector.title == "Let Her start connector “files” on machine “box”" && connector.warning != nil)
    #expect(connector.lines == ["Command: npx -y \"my server\"", "Environment: A=\"line\\nbreak\"", "Environment: B=2", "Environment: C=3"])
    let removed = try SigningPreview.card(admin {
        $0.setHerCommandConnector.name = "files"
        $0.setHerCommandConnector.remove = true
    }, hints)
    #expect(removed.title == "Remove Her’s connector “files” from machine “box”")
}

private final class StubFFITransport: LocalFFITransport, @unchecked Sendable {
    private let lock = NSLock()
    var frames: [Data] = []
    var closedIDs: [Int64] = []

    func unary(method: String, requestData: Data, timeoutSeconds: Int) throws -> Data {
        #expect(method == "GetStatus")
        var res = Hermesh_Local_V1_GetStatusResponse()
        res.initialized = true
        res.relayConnected = true
        res.relayHealth.rttMs = 42
        return try res.serializedData()
    }

    func openStream(method: String, requestData: Data) -> Int64 { 7 }

    func nextFrame(streamID: Int64) throws -> Data? {
        lock.lock()
        defer { lock.unlock() }
        guard !frames.isEmpty else { return nil }
        return frames.removeFirst()
    }

    func closeStream(streamID: Int64) {
        lock.lock()
        closedIDs.append(streamID)
        lock.unlock()
    }
}

@Test func localFFITransportUnaryAndStream() async throws {
    let stub = StubFFITransport()
    var w1 = Hermesh_Local_V1_WatchResponse()
    w1.reset = true
    var w2 = Hermesh_Local_V1_WatchResponse()
    w2.status.relayConnected = true
    stub.frames = [try w1.serializedData(), try w2.serializedData()]

    let api = LocalAPI(endpoint: .loopback(port: 0, token: ""), ffi: stub)
    let st: Hermesh_Local_V1_GetStatusResponse = try await api.call("GetStatus", Hermesh_Local_V1_GetStatusRequest())
    #expect(st.initialized && st.relayConnected && st.relayHealth.rttMs == 42)

    var received: [Hermesh_Local_V1_WatchResponse] = []
    for try await msg in api.stream("Watch", Hermesh_Local_V1_WatchRequest(), as: Hermesh_Local_V1_WatchResponse.self) {
        received.append(msg)
    }
    #expect(received.count == 2 && received[0].reset && received[1].status.relayConnected)
    #expect(stub.closedIDs == [7])
}

@Test func appIconBadgeCountsItemsWaitingOnTheOwner() {
    var waiting = Hermesh_Session_V1_Session()
    waiting.sessionID = "s_wait"
    waiting.status = .waitingInput
    var failed = Hermesh_Session_V1_Session()
    failed.sessionID = "s_fail"
    failed.status = .crashed
    var running = Hermesh_Session_V1_Session()
    running.sessionID = "s_run"
    running.status = .running

    var pairing = Hermesh_Local_V1_PairingDetails()
    pairing.code = "PAIR-1"

    var herUnread = Hermesh_Local_V1_Machine()
    herUnread.machineID = "m_1"
    herUnread.her.enabled = true
    herUnread.her.unread = 4
    var herRead = Hermesh_Local_V1_Machine()
    herRead.machineID = "m_2"
    herRead.her.enabled = true
    herRead.her.unread = 0
    var herOff = Hermesh_Local_V1_Machine()
    herOff.machineID = "m_3"
    herOff.her.enabled = false
    herOff.her.unread = 2

    let initial = NoticeKey.badgeItems(sessions: [waiting, failed, running], pairings: [pairing], machines: [herUnread, herRead, herOff])
    #expect(initial == ["session:s_wait", "pairing:PAIR-1", "her:m_1"])

    func notice(_ kind: String, _ edit: (inout Hermesh_Session_V1_Notice) -> Void) -> Hermesh_Session_V1_Notice {
        var n = Hermesh_Session_V1_Notice()
        n.kind = kind
        edit(&n)
        return n
    }

    var items: Set<String> = []
    // New sessions and completed/failed turns do not add a badge.
    items = NoticeKey.applyingNotice(items, notice("session_started") { $0.sessionID = "s_1" })
    items = NoticeKey.applyingNotice(items, notice("turn_done") { $0.sessionID = "s_1" })
    items = NoticeKey.applyingNotice(items, notice("failure") { $0.sessionID = "s_1" })
    #expect(items.isEmpty)

    // Repeated notices for the same session or Her environment count once each.
    items = NoticeKey.applyingNotice(items, notice("question") { $0.sessionID = "s_1" })
    items = NoticeKey.applyingNotice(items, notice("session_request") { $0.sessionID = "s_1" })
    items = NoticeKey.applyingNotice(items, notice("her") { $0.machineID = "m_1"; $0.herKind = "message" })
    items = NoticeKey.applyingNotice(items, notice("her") { $0.machineID = "m_1"; $0.herKind = "approval" })
    items = NoticeKey.applyingNotice(items, notice("pairing") { $0.pairingCode = "CODE-9" })
    #expect(items == ["session:s_1", "her:m_1", "pairing:CODE-9"] && items.count == 3)

    // When a waiting session's turn later finishes or fails, its waiting badge clears.
    items = NoticeKey.applyingNotice(items, notice("turn_done") { $0.sessionID = "s_1" })
    #expect(items == ["her:m_1", "pairing:CODE-9"] && items.count == 2)
}
