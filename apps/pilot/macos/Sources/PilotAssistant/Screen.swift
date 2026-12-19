import AppKit
import ScreenCaptureKit
import PilotCore

/// What the model sees: one display, as pixels. No translation layer.
@MainActor protocol Eyes: AnyObject {
    func capture() async throws -> Shot
    /// Wait until the screen stops changing, or 2 seconds.
    func settle() async throws
    /// Plain facts that pixels do not carry well.
    func context() -> String
}

@MainActor final class Screen: Eyes {
    static let hidden: Set<String> = ["com.apple.Passwords", "com.apple.keychainaccess", "com.apple.systempreferences"]

    /// The display holding the frontmost app's front window, else the main display.
    private func activeDisplay() -> CGDirectDisplayID {
        guard let front = NSWorkspace.shared.frontmostApplication?.processIdentifier,
              let infos = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [Object],
              let info = infos.first(where: { $0[kCGWindowOwnerPID as String] as? pid_t == front && $0[kCGWindowLayer as String] as? Int == 0 }),
              let dict = info[kCGWindowBounds as String] as? NSDictionary, let rect = CGRect(dictionaryRepresentation: dict) else {
            return CGMainDisplayID()
        }
        var id = CGDirectDisplayID()
        var count: UInt32 = 0
        guard CGGetDisplaysWithPoint(CGPoint(x: rect.midX, y: rect.midY), 1, &id, &count) == .success, count == 1 else { return CGMainDisplayID() }
        return id
    }

    private func filter() async throws -> (SCContentFilter, SCDisplay) {
        guard CGPreflightScreenCaptureAccess() else { throw Failure.permissions }
        let id = activeDisplay()
        let content = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true)
        guard let display = content.displays.first(where: { $0.displayID == id }) ?? content.displays.first else { throw Failure.permissions }
        let excluded = content.applications.filter { $0.processID == getpid() || Self.hidden.contains($0.bundleIdentifier) }
        return (SCContentFilter(display: display, excludingApplications: excluded, exceptingWindows: []), display)
    }

    private func image(_ filter: SCContentFilter, width: Int, height: Int) async throws -> CGImage {
        let config = SCStreamConfiguration()
        config.width = width
        config.height = height
        config.showsCursor = true
        config.capturesAudio = false
        return try await SCScreenshotManager.captureImage(contentFilter: filter, configuration: config)
    }

    nonisolated static func fingerprint(of image: CGImage, width: Int = 48, height: Int = 30, topCrop: Double = 0.06) -> [UInt8] {
        guard image.width > 0, image.height > 0, width > 0, height > 0 else { return [] }
        let cropY = min(max(0, Int(Double(image.height) * topCrop)), max(0, image.height - 1))
        let cropRect = CGRect(x: 0, y: cropY, width: image.width, height: image.height - cropY)
        guard let cropped = image.cropping(to: cropRect) else { return [] }
        var bytes = [UInt8](repeating: 0, count: width * height)
        guard let context = CGContext(data: &bytes, width: width, height: height, bitsPerComponent: 8, bytesPerRow: width,
                                      space: CGColorSpaceCreateDeviceGray(), bitmapInfo: 0) else { return [] }
        context.interpolationQuality = .low
        context.draw(cropped, in: CGRect(x: 0, y: 0, width: width, height: height))
        return bytes
    }

    func capture() async throws -> Shot {
        let (filter, display) = try await filter()
        let scale = min(1, 1280 / Double(max(display.width, display.height)))
        let cg = try await image(filter, width: Int(Double(display.width) * scale), height: Int(Double(display.height) * scale))
        try Task.checkCancellation()
        let bitmap = NSBitmapImageRep(cgImage: cg)
        let fp = Self.fingerprint(of: cg)
        // Qwen Omni accepts at most 256 KB of base64 per image.
        for quality in [0.75, 0.55, 0.4, 0.3] {
            if let data = bitmap.representation(using: .jpeg, properties: [.compressionFactor: quality]), data.count <= 180_000 {
                return Shot(jpeg: data, frame: CGDisplayBounds(display.displayID), displayID: display.displayID,
                            capturedAt: .now, fingerprint: fp)
            }
        }
        throw Failure.permissions
    }

    func settle() async throws {
        try await Task.sleep(for: .milliseconds(200))
        let (filter, _) = try await filter()
        let deadline = ContinuousClock.now + .seconds(2)
        var last: Data?
        while ContinuousClock.now < deadline {
            try Task.checkCancellation()
            let thumb = NSBitmapImageRep(cgImage: try await image(filter, width: 96, height: 60)).tiffRepresentation
            if thumb != nil, thumb == last { return }
            last = thumb
            try await Task.sleep(for: .milliseconds(150))
        }
    }

    func context() -> String {
        let app = NSWorkspace.shared.frontmostApplication
        var title = ""
        if let pid = app?.processIdentifier,
           let infos = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [Object],
           let info = infos.first(where: { $0[kCGWindowOwnerPID as String] as? pid_t == pid && $0[kCGWindowLayer as String] as? Int == 0 }) {
            title = info[kCGWindowName as String] as? String ?? ""
        }
        let time = Date().formatted(.dateTime.year().month().day().weekday().hour().minute())
        return "Frontmost app: \(app?.localizedName ?? "unknown"). Window: \(title.prefix(200)). Local time: \(time)."
    }
}
