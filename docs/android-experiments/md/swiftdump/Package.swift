// swift-tools-version:5.9
import PackageDescription
let package = Package(name: "swiftdump", platforms: [.macOS(.v13)],
  dependencies: [.package(path: "../swift-markdown")],
  targets: [.executableTarget(name: "swiftdump", dependencies: [.product(name: "Markdown", package: "swift-markdown")])])
