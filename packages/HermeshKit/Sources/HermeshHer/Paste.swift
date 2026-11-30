import Foundation

// Long words in the composer and in a bubble (the Mac's attachments.ts): words pasted too long for the composer go
// as a file of them, which can be put back as words while it is short enough; a bubble shows only the beginning of
// very long words, since a hundred thousand characters in one bubble draw nothing and a million hold the page.

/// Words pasted longer than this go as a file, not into the composer.
public let herPasteFileOver = 5000
/// A file of pasted words no longer than this can be put back into the composer as words.
public let herPasteTextMax = 20000
/// What a file of pasted words is called.
public let herPastedName = "pasted-text.txt"
/// A bubble shows this much of its words, and the rest on a sheet.
public let herBubbleMax = 3000

/// What a paste too long for the composer leaves: the composer's words without it, and the words pasted. Nil
/// unless `now` is `was` with more than `herPasteFileOver` characters put in at one place (over a selection too).
public func herLongPaste(was: String, now: String) -> (text: String, pasted: String)? {
    // In bytes first, which costs nothing: typing never gets past this.
    guard now.utf8.count - was.utf8.count > herPasteFileOver else { return nil }
    let old = Array(was), new = Array(now)
    var head = 0
    while head < old.count, old[head] == new[head] { head += 1 }
    var tail = 0
    while tail < old.count - head, old[old.count - 1 - tail] == new[new.count - 1 - tail] { tail += 1 }
    let pasted = new[head ..< new.count - tail]
    guard pasted.count > herPasteFileOver else { return nil }
    return (String(new[..<head] + new[(new.count - tail)...]), String(pasted))
}

/// The composer's words with a file of pasted words put back after them.
public func herWithPasted(_ text: String, _ pasted: String) -> String {
    text.isEmpty || text.hasSuffix("\n") ? text + pasted : text + "\n" + pasted
}

/// The beginning of words too long for a bubble; nil for words it shows whole.
public func herBubbleStart(_ text: String) -> String? {
    guard let end = text.index(text.startIndex, offsetBy: herBubbleMax, limitedBy: text.endIndex), end < text.endIndex else { return nil }
    return String(text[..<end])
}
