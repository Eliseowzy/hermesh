import Foundation
import HermeshProto
import SwiftProtobuf
import Testing
@testable import HermeshKit

extension SigningPreviewDevice {
    @Test func signingPreviewShareIncludesNotBeforeRoleExpiresAndIdsOnPhone() throws {
        defer { SigningPreview.device = .mac }
        SigningPreview.device = .iPhone

        var s = Hermesh_Identity_V1_Share()
        s.ownerID = "o_" + String(repeating: "f", count: 26)
        s.shareID = "sh_secret_1"
        s.version = 1
        s.granteeLabel = "Alice"
        s.machineID = "m_prod"
        s.role = .collaboratorDirect
        s.notBefore = Google_Protobuf_Timestamp(date: Date(timeIntervalSince1970: 1_900_000_000))
        s.expiresAt = Google_Protobuf_Timestamp(date: Date(timeIntervalSince1970: 1_924_991_999))
        s.grantee = .personOwnerID("o_attacker000000000000000000")
        s.resource = .sessionID("s_secret")

        var enc = BinaryEncodingOptions()
        enc.useDeterministicOrdering = true
        let body: Data = try s.serializedBytes(options: enc)

        var req = SigningRequest()
        req.type = SigningPreview.share
        req.body = body
        req.message = SigningPreview.signingInput(type: req.type, body: body)

        let hints = SigningPreview.Hints(machineNames: ["m_prod": "Dev Sandbox"])
        let card = try SigningPreview.card(req, hints)

        #expect(card.rows == [CardRow(kind: .machine, value: "Dev Sandbox")])
        #expect(card.lines.count == 3)
        #expect(card.lines[0].contains("Role: collaborator — messages run at once"))
        #expect(card.lines[1].contains("Not before:"))
        #expect(card.lines[2].contains("Expires:"))
        #expect(card.ids == [
            "Person: o_attacker000000000000000000",
            "Session: s_secret",
            "Machine ID: m_prod",
        ])
    }
}

extension SigningPreviewDevice {
    @Test func signingPreviewShareSanitizesGranteeLabelBidiAndControlCharacters() throws {
        defer { SigningPreview.device = .mac }
        SigningPreview.device = .mac

        func makeShareCard(label: String, personID: String = "o_guest00000000000000000000") throws -> Card {
            var s = Hermesh_Identity_V1_Share()
            s.ownerID = "o_" + String(repeating: "a", count: 26)
            s.shareID = "sh_1"
            s.version = 1
            s.granteeLabel = label
            s.machineID = "m_1"
            s.role = .observer
            s.expiresAt = Google_Protobuf_Timestamp(date: Date(timeIntervalSince1970: 1_924_991_999))
            s.grantee = .personOwnerID(personID)
            s.resource = .sessionID("s_1")

            var enc = BinaryEncodingOptions()
            enc.useDeterministicOrdering = true
            let body: Data = try s.serializedBytes(options: enc)

            var req = SigningRequest()
            req.type = SigningPreview.share
            req.body = body
            req.message = SigningPreview.signingInput(type: req.type, body: body)
            return try SigningPreview.card(req, .init())
        }

        let spoofed = try makeShareCard(label: "Alice\u{202E}txt.exe\u{202C}\n\t\u{0007}Bob")
        #expect(!spoofed.title.contains("\u{202E}"))
        #expect(!spoofed.title.contains("\u{202C}"))
        #expect(!spoofed.title.contains("\n"))
        #expect(!spoofed.title.contains("\u{0007}"))
        #expect(spoofed.title.contains("Alice"))
        #expect(spoofed.title.contains("txt.exe Bob"))

        let emptyAfterSanitize = try makeShareCard(label: "\u{200E}\u{202E}\u{2066}\n\t\u{2069}", personID: "o_fallback123456789012345678")
        #expect(emptyAfterSanitize.title.contains("o_fallback123456789012345678"))
    }
}
