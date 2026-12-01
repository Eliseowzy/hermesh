// swift-tools-version:6.0
import PackageDescription

// hermesh-power: macOS LaunchDaemon helper (SMAppService.daemon) that holds
// `pmset -a disablesleep 1` while hermeshd keeps an open lease and battery/thermal
// conditions are safe, reverting immediately to `0` on disconnect, low battery,
// high thermal state, or SIGTERM.
let package = Package(
    name: "HermeshPower",
    platforms: [.macOS(.v14)],
    targets: [
        .executableTarget(
            name: "hermesh-power",
            path: "Sources/HermeshPower",
            swiftSettings: [.swiftLanguageMode(.v5)]
        ),
        .testTarget(name: "HermeshPowerTests", dependencies: ["hermesh-power"]),
    ]
)
