import CoreGraphics
import CoreText
import Foundation
import HermeshProto
import ImageIO
import UniformTypeIdentifiers

/// Renders pure character avatars (120×120 PNG) for iOS Communication
/// Notifications: coding agent marks, Her's expressive moods (smiling on
/// replies, raised paw when waiting on the owner), Her → Agent dual-circle
/// handoffs, and the security shield for pairing requests.
public enum NoticeAvatar {
    private static let size = 120

    public static func senderID(for n: Notice) -> String {
        switch n.kind {
        case "her":
            return "her:\(n.machineID):\(n.botID.isEmpty ? "her" : n.botID):\(n.herKind)"
        case "pairing":
            return "pairing"
        case "session_started":
            return "handoff:\(n.grant):\(n.agent)"
        default:
            return "agent:\(n.agent.isEmpty ? "hermesh" : n.agent)"
        }
    }

    public static func png(for n: Notice) -> Data? {
        switch n.kind {
        case "pairing":
            return renderSingle(named: "shield")
        case "her":
            let name = n.botName.trimmingCharacters(in: .whitespacesAndNewlines)
            if name.isEmpty || name == "Her" {
                let mood = (n.herKind == "approval" || n.herKind == "question") ? "her-paw" : "her-happy"
                return renderSingle(named: mood)
            }
            return renderMonogram(name: name, seed: n.botID)
        case "session_started":
            let agentName = "agent-\(n.agent)"
            if n.grant == "Her", let from = loadCGImage(named: "her-curious"), let to = loadCGImage(named: agentName) {
                return renderDualHandoff(from: from, to: to)
            }
            if let single = renderSingle(named: agentName) { return single }
            return n.agent.isEmpty ? nil : renderMonogram(name: agentTitle(n.agent), seed: n.agent)
        case "question", "session_request", "failure", "turn_done":
            let agentName = "agent-\(n.agent)"
            if let single = renderSingle(named: agentName) { return single }
            return n.agent.isEmpty ? nil : renderMonogram(name: agentTitle(n.agent), seed: n.agent)
        default:
            return nil
        }
    }

    private static func loadCGImage(named name: String) -> CGImage? {
        let url = Bundle.module.url(forResource: name, withExtension: "png")
            ?? Bundle.module.url(forResource: name, withExtension: "png", subdirectory: "NoticeAvatars")
        guard let url, let src = CGImageSourceCreateWithURL(url as CFURL, nil) else { return nil }
        return CGImageSourceCreateImageAtIndex(src, 0, nil)
    }

    private static func makeContext() -> CGContext? {
        let space = CGColorSpaceCreateDeviceRGB()
        return CGContext(
            data: nil,
            width: size,
            height: size,
            bitsPerComponent: 8,
            bytesPerRow: size * 4,
            space: space,
            bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
        )
    }

    private static func encodePNG(_ ctx: CGContext) -> Data? {
        guard let image = ctx.makeImage() else { return nil }
        let out = NSMutableData()
        guard let dest = CGImageDestinationCreateWithData(out, UTType.png.identifier as CFString, 1, nil) else { return nil }
        CGImageDestinationAddImage(dest, image, nil)
        guard CGImageDestinationFinalize(dest) else { return nil }
        return out as Data
    }

    private static func renderSingle(named name: String) -> Data? {
        guard let img = loadCGImage(named: name), let ctx = makeContext() else { return nil }
        ctx.interpolationQuality = .high
        let rect = CGRect(x: 0, y: 0, width: size, height: size)
        ctx.addEllipse(in: rect)
        ctx.clip()
        ctx.draw(img, in: rect)
        return encodePNG(ctx)
    }

    private static func renderDualHandoff(from: CGImage, to: CGImage) -> Data? {
        guard let ctx = makeContext() else { return nil }
        ctx.interpolationQuality = .high
        let s = CGFloat(size)
        let fromSize = round(s * 0.68)
        let toSize = round(s * 0.64)
        // CoreGraphics origin is bottom-left: top-left is y = s - fromSize - 2, bottom-right is y = 2.
        let fromRect = CGRect(x: 2, y: s - fromSize - 2, width: fromSize, height: fromSize)
        let toRect = CGRect(x: s - toSize - 2, y: 2, width: toSize, height: toSize)

        ctx.saveGState()
        ctx.addEllipse(in: fromRect)
        ctx.clip()
        ctx.draw(from, in: fromRect)
        ctx.restoreGState()

        // Punch a crisp 4px transparent separator ring around the bottom-right avatar.
        ctx.saveGState()
        ctx.setBlendMode(.clear)
        ctx.fillEllipse(in: toRect.insetBy(dx: -4, dy: -4))
        ctx.restoreGState()

        ctx.saveGState()
        ctx.addEllipse(in: toRect)
        ctx.clip()
        ctx.draw(to, in: toRect)
        ctx.restoreGState()

        return encodePNG(ctx)
    }

    private static func renderMonogram(name: String, seed: String) -> Data? {
        guard let ctx = makeContext() else { return nil }
        let palette: [(CGFloat, CGFloat, CGFloat)] = [
            (0.42, 0.65, 0.89),
            (0.51, 0.80, 0.57),
            (0.90, 0.56, 0.38),
            (0.66, 0.56, 0.84),
            (0.40, 0.76, 0.75),
            (0.91, 0.55, 0.63),
        ]
        let hash = seed.unicodeScalars.reduce(0) { ($0 &* 31) &+ Int($1.value) }
        let (r, g, b) = palette[abs(hash) % palette.count]
        let rect = CGRect(x: 0, y: 0, width: size, height: size)
        ctx.setFillColor(red: r, green: g, blue: b, alpha: 1)
        ctx.fillEllipse(in: rect)

        let initial = String(name.trimmingCharacters(in: .whitespacesAndNewlines).prefix(1)).uppercased()
        guard !initial.isEmpty else { return encodePNG(ctx) }
        let font = CTFontCreateWithName("HelveticaNeue-Bold" as CFString, 56, nil)
        let color = CGColor(red: 0.12, green: 0.14, blue: 0.20, alpha: 0.88)
        let attrs: [NSAttributedString.Key: Any] = [
            NSAttributedString.Key(kCTFontAttributeName as String): font,
            NSAttributedString.Key(kCTForegroundColorAttributeName as String): color,
        ]
        let line = CTLineCreateWithAttributedString(NSAttributedString(string: initial, attributes: attrs))
        var ascent: CGFloat = 0, descent: CGFloat = 0, leading: CGFloat = 0
        let width = CGFloat(CTLineGetTypographicBounds(line, &ascent, &descent, &leading))
        ctx.textPosition = CGPoint(x: (CGFloat(size) - width) / 2, y: (CGFloat(size) - ascent + descent) / 2)
        CTLineDraw(line, ctx)
        return encodePNG(ctx)
    }
}
