import Foundation
import Testing
@testable import HermeshHer

@Test func aFilesPlaceIsKeptByItsContentElseByWhereItIs() {
    #expect(herReadingKey(path: "/w/q3.md", sha256: "aa") == "sha256:aa")
    #expect(herReadingKey(path: "/w/q3.md", sha256: nil) == "path:/w/q3.md")
    #expect(herReadingKey(path: "/w/q3.md", sha256: "") == "path:/w/q3.md")
}

@Test func theListReadsEachFilesLatestPlace() throws {
    let j = try JSON.parse(Data(#"{"places":[{"path":"/w/q3.md","sha256":"aa","at":3000,"seq":4},{"path":"/w/notes.txt","at":5000,"seq":3},{"path":"/w/old.md","sha256":"aa","at":9000,"seq":1}]}"#.utf8))
    let places = herReadingPlaces(j)
    // The same content sent twice is one file: the latest place is its.
    #expect(places == ["sha256:aa": 3000, "path:/w/notes.txt": 5000])
}

@Test func aRowSaysHowFarOnlyPartWay() {
    #expect(herReadPercent(nil) == nil)
    #expect(herReadPercent(30) == nil)
    #expect(herReadPercent(7000) == 70)
    #expect(herReadPercent(9960) == nil)
}

@Test func aPagesPlaceIsHowFarItIsScrolled() {
    #expect(herReadAt(offset: 600, content: 2200, container: 1000) == 5000)
    #expect(herReadAt(offset: -40, content: 2200, container: 1000) == 0)
    #expect(herReadAt(offset: 0, content: 800, container: 1000) == herReadEnd)
}

@Test func herRowSaysWhenAPlaceMoved() throws {
    let j = try JSON.parse(Data(#"{"id":"b1","reading_latest":12}"#.utf8))
    #expect(HerBot(j)?.readingLatest == 12)
    #expect(HerBot(try JSON.parse(Data(#"{"id":"b1"}"#.utf8)))?.readingLatest == 0)
}

@Test func aSentFileCarriesItsContentsHash() {
    let file = HerFile(path: "/w/q3.md", name: "q3.md", size: 10, image: false, snapshot: nil, sha256: "aa")
    #expect(file.readingKey == "sha256:aa")
}
