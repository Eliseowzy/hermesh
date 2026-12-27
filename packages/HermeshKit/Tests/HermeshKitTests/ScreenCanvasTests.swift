import CoreVideo
import Foundation
import Testing
@testable import HermeshKit

@Suite struct ScreenCanvasTests {
    private func message(_ kind: Character, _ body: [UInt8] = []) -> Data { Data([kind.asciiValue!] + [UInt8](repeating: 0, count: 12) + body) }

    /// What comes is only as good as the machine that sent it: nothing of it may stop the app.
    @Test func ignoresNonsense() {
        let c = ScreenCanvas()
        #expect(c.take(Data()) != .changed)
        for k in "psrwcz" { for n in [0, 1, 9, 10, 40] {
            #expect(c.take(message(k, [UInt8](repeating: 255, count: n))) != .changed)
        } }
        #expect(c.shown == nil)
    }

    @Test func wakesWithARealPicture() {
        let c = ScreenCanvas()
        #expect(c.take(ScreenCanvas.smallest) == .changed)
        #expect(c.shown.map(CVPixelBufferGetWidth) == 640)
    }

    /// Each place is in one part, the same as the machine's (Parts.swift).
    @Test func partsCoverThePicture() {
        #expect(ScreenCanvas.part(0, 0, 1920, 1200) == 0)
        #expect(ScreenCanvas.part(1023, 0, 1920, 1200) == 0)
        #expect(ScreenCanvas.part(1024, 0, 1920, 1200) == 1)
        #expect(ScreenCanvas.part(1919, 1199, 1920, 1200) == 23)
        #expect(ScreenCanvas.part(1920, 0, 1920, 1200) == nil)
    }
}
