import Foundation

// Where the owner left off in the files Her sent (docs/her-reading.md §3), kept on Her's machine for every device: a
// file opens where it was last left, on this iPhone or another device, and its row says how far it was read. A
// place is in ten-thousandths of the file: 10000 is its end.

/// The end of a file, in ten-thousandths.
public let herReadEnd = 10_000

/// What a file's place is kept by: its content when known, else where it is, as her keeps it.
public func herReadingKey(path: String, sha256: String?) -> String {
    if let sha256, !sha256.isEmpty { return "sha256:\(sha256)" }
    return "path:\(path)"
}

extension HerFile {
    /// What its place is kept by.
    public var readingKey: String { herReadingKey(path: path, sha256: sha256) }
}

/// reading/list: the places left in a bot's files, by what each is kept by.
public func herReadingPlaces(_ j: JSON) -> [String: Int] {
    var places: [String: Int] = [:]
    for p in (j["places"].array ?? []).reversed() {
        guard let path = p["path"].string, let at = p["at"].int else { continue }
        places[herReadingKey(path: path, sha256: p["sha256"].string)] = at
    }
    return places
}

/// A whole percentage of a place, for a file's row: none for a file not begun or read to its end.
public func herReadPercent(_ at: Int?) -> Int? {
    guard let at else { return nil }
    let pct = Int((Double(at) / 100).rounded())
    return pct > 0 && pct < 100 ? pct : nil
}

/// How far a page is through what it shows, in ten-thousandths: all of it when it fits.
public func herReadAt(offset: Double, content: Double, container: Double) -> Int {
    let room = content - container
    guard room > 0 else { return herReadEnd }
    return Int((min(max(offset / room, 0), 1) * Double(herReadEnd)).rounded())
}
