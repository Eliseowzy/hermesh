import Testing
@testable import HermeshSessions

@Test func hasProviderUpdateMatchesBackendRules() {
    #expect(hasProviderUpdate(current: "1.1.99", target: "1.1.100"))
    #expect(hasProviderUpdate(current: "0.171.0", target: "0.172.0"))
    #expect(hasProviderUpdate(current: "1.1", target: "1.1.1"))
    #expect(hasProviderUpdate(current: "1.1.99+build.1", target: "1.1.100+build.2"))

    // Same version or installed version newer than the latest release: never downgrade.
    #expect(!hasProviderUpdate(current: "1.1.100", target: "1.1.100"))
    #expect(!hasProviderUpdate(current: "1.1.101", target: "1.1.100"))
    #expect(!hasProviderUpdate(current: "1.2.0", target: "1.1.100"))
    #expect(!hasProviderUpdate(current: "1.1.100+build.1", target: "1.1.100+build.2"))

    #expect(hasProviderUpdate(current: "1.9.9", target: "2.0.0"))

    // Older major, prerelease, or invalid strings are rejected.
    #expect(!hasProviderUpdate(current: "2.0.0", target: "1.1.100"))
    #expect(!hasProviderUpdate(current: "1.1.99-beta.1", target: "1.1.100"))
    #expect(!hasProviderUpdate(current: "1.1.99", target: "1.1.100-rc.1"))
    #expect(!hasProviderUpdate(current: "01.1.99", target: "1.1.100"))
    #expect(!hasProviderUpdate(current: "v1.1.99", target: "1.1.100"))
    #expect(!hasProviderUpdate(current: "1.1.99+", target: "1.1.100"))
    #expect(!hasProviderUpdate(current: "1.1.99+a..b", target: "1.1.100"))
    #expect(!hasProviderUpdate(current: "", target: "1.1.100"))
    #expect(!hasProviderUpdate(current: "1.1.99", target: ""))
    #expect(!hasProviderUpdate(current: nil, target: "1.1.100"))
}
