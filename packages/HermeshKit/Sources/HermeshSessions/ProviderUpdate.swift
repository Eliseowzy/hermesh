/// Whether `target` is a newer stable release than `current` (matches `newerProviderVersion` in
/// `internal/machine/provider_maintenance.go`).
public func hasProviderUpdate(current: String?, target: String?) -> Bool {
    guard let current, let target,
          let a = parseStableSemver(current),
          let b = parseStableSemver(target) else {
        return false
    }
    let major = compareDecimal(b.major, a.major)
    if major != 0 { return major > 0 }
    let minor = compareDecimal(b.minor, a.minor)
    if minor != 0 { return minor > 0 }
    return compareDecimal(b.patch, a.patch) > 0
}

private func parseStableSemver(_ version: String) -> (major: Substring, minor: Substring, patch: Substring)? {
    guard !version.isEmpty else { return nil }
    let core: Substring
    if let plus = version.firstIndex(of: "+") {
        let build = version[version.index(after: plus)...]
        guard !build.isEmpty else { return nil }
        for seg in build.split(separator: ".", omittingEmptySubsequences: false) {
            guard !seg.isEmpty, seg.unicodeScalars.allSatisfy(isBuildChar) else { return nil }
        }
        core = version[..<plus]
    } else {
        core = version[...]
    }
    let parts = core.split(separator: ".", omittingEmptySubsequences: false)
    guard (1...3).contains(parts.count), parts.allSatisfy(isCanonicalDecimal) else { return nil }
    return (parts[0], parts.count > 1 ? parts[1] : "0", parts.count > 2 ? parts[2] : "0")
}

private func isCanonicalDecimal(_ s: Substring) -> Bool {
    guard let first = s.utf8.first else { return false }
    if s.utf8.count > 1 && first == UInt8(ascii: "0") { return false }
    return s.utf8.allSatisfy { $0 >= UInt8(ascii: "0") && $0 <= UInt8(ascii: "9") }
}

private func isBuildChar(_ s: UnicodeScalar) -> Bool {
    let v = s.value
    return (v >= 0x30 && v <= 0x39)
        || (v >= 0x41 && v <= 0x5A)
        || (v >= 0x61 && v <= 0x7A)
        || v == 0x2D
}

private func compareDecimal(_ lhs: Substring, _ rhs: Substring) -> Int {
    if lhs.utf8.count != rhs.utf8.count {
        return lhs.utf8.count < rhs.utf8.count ? -1 : 1
    }
    if lhs.utf8.elementsEqual(rhs.utf8) { return 0 }
    return lhs.utf8.lexicographicallyPrecedes(rhs.utf8) ? -1 : 1
}
