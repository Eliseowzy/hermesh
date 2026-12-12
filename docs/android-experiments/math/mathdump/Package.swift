// swift-tools-version:5.9
import PackageDescription
let package = Package(name: "mathdump", platforms: [.macOS(.v13)], dependencies: [.package(name: "SwiftMath", path: "../lib-SwiftMath")],
  targets: [.executableTarget(name: "mathdump", dependencies: [.product(name: "SwiftMath", package: "SwiftMath")])])
