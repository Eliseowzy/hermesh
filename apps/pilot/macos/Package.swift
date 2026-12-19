// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "HerPilot",
    platforms: [.macOS(.v14)],
    targets: [
        .target(name: "PilotCore"),
        .executableTarget(name: "HerPilot", dependencies: ["PilotCore"]),
        .executableTarget(name: "PilotAssistant", dependencies: ["PilotCore"], swiftSettings: [.swiftLanguageMode(.v5)]),
        .testTarget(name: "AssistantTests", dependencies: ["PilotAssistant", "PilotCore"],swiftSettings:[.swiftLanguageMode(.v5)]),
        .testTarget(name: "PilotCoreTests", dependencies: ["PilotCore"]),
    ]
)
