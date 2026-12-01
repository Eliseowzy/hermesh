import Foundation
import XCTest
@testable import hermesh_power

final class PowerControllerTests: XCTestCase {
    private var tmpDir: URL!
    private var armedPath: String!

    override func setUpWithError() throws {
        tmpDir = FileManager.default.temporaryDirectory.appendingPathComponent("hermesh-power-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: tmpDir, withIntermediateDirectories: true)
        armedPath = tmpDir.appendingPathComponent("power.armed").path
    }

    override func tearDownWithError() throws {
        try? FileManager.default.removeItem(at: tmpDir)
    }

    func testClientLeaseArmsAndDisarmsImmediately() {
        var calls: [Bool] = []
        let env = PowerEnvironment(onACPower: true, batteryPercent: 80, thermalState: .nominal)
        let ctrl = PowerController(
            armedFile: armedPath,
            runPmset: { calls.append($0); return true },
            readEnvironment: { env }
        )

        ctrl.reconcile()
        XCTAssertEqual(calls, [])
        XCTAssertFalse(ctrl.armed)

        ctrl.clientConnected(10)
        XCTAssertEqual(calls, [true])
        XCTAssertTrue(ctrl.armed)
        XCTAssertTrue(FileManager.default.fileExists(atPath: armedPath))

        // Second client keeps it armed without redundant pmset calls.
        ctrl.clientConnected(11)
        XCTAssertEqual(calls, [true])

        // First disconnect still has one active client.
        ctrl.clientDisconnected(10)
        XCTAssertEqual(calls, [true])
        XCTAssertTrue(ctrl.armed)

        // Last disconnect immediately disarms and clears marker.
        ctrl.clientDisconnected(11)
        XCTAssertEqual(calls, [true, false])
        XCTAssertFalse(ctrl.armed)
        XCTAssertFalse(FileManager.default.fileExists(atPath: armedPath))
    }

    func testLowBatteryAndThermalCircuitBreakerAndRecovery() {
        var calls: [Bool] = []
        var env = PowerEnvironment(onACPower: false, batteryPercent: 55, thermalState: .nominal)
        let ctrl = PowerController(
            armedFile: armedPath,
            runPmset: { calls.append($0); return true },
            readEnvironment: { env }
        )

        ctrl.clientConnected(10)
        XCTAssertEqual(calls, [true])
        XCTAssertTrue(ctrl.armed)

        // Battery hits 20% while unplugged -> immediately restore sleep.
        env = PowerEnvironment(onACPower: false, batteryPercent: 20, thermalState: .nominal)
        ctrl.environmentChanged()
        XCTAssertEqual(calls, [true, false])
        XCTAssertFalse(ctrl.armed)

        // Plugging into AC power even at 20% -> safe again, re-arms automatically.
        env = PowerEnvironment(onACPower: true, batteryPercent: 20, thermalState: .nominal)
        ctrl.environmentChanged()
        XCTAssertEqual(calls, [true, false, true])
        XCTAssertTrue(ctrl.armed)

        // Thermal pressure becomes serious -> immediately restore sleep even on AC.
        env = PowerEnvironment(onACPower: true, batteryPercent: 90, thermalState: .serious)
        ctrl.environmentChanged()
        XCTAssertEqual(calls, [true, false, true, false])
        XCTAssertFalse(ctrl.armed)

        // Cooling back to fair -> re-arms while client remains connected.
        env = PowerEnvironment(onACPower: true, batteryPercent: 90, thermalState: .fair)
        ctrl.environmentChanged()
        XCTAssertEqual(calls, [true, false, true, false, true])
        XCTAssertTrue(ctrl.armed)

        // Shutdown (SIGTERM) disarms immediately.
        ctrl.shutdown()
        XCTAssertEqual(calls, [true, false, true, false, true, false])
        XCTAssertFalse(ctrl.armed)
    }

    func testStaleArmedMarkerRecoveredOnBootWithoutTouchingUntrackedSystem() {
        var calls: [Bool] = []
        let env = PowerEnvironment(onACPower: true, batteryPercent: 100, thermalState: .nominal)

        // 1. No marker file and no clients -> does NOT touch user's manual pmset settings.
        let untouched = PowerController(
            armedFile: armedPath,
            runPmset: { calls.append($0); return true },
            readEnvironment: { env }
        )
        untouched.reconcile()
        XCTAssertEqual(calls, [])

        // 2. Marker file left behind from hard power-off -> resets disablesleep 0 on boot.
        try? Data("1\n".utf8).write(to: URL(fileURLWithPath: armedPath))
        let recovered = PowerController(
            armedFile: armedPath,
            runPmset: { calls.append($0); return true },
            readEnvironment: { env }
        )
        recovered.reconcile()
        XCTAssertEqual(calls, [false])
        XCTAssertFalse(FileManager.default.fileExists(atPath: armedPath))
    }
}
