import HermeshSessions
import XCTest

final class LayoutTests: XCTestCase {
    private func layout(_ width: Double, menu: Double = 322, expanded: Bool = true, panel: Bool = false, fold: Bool = false) -> WideLayout {
        wideLayout(width: width, menu: menu, expanded: expanded, panel: panel, fold: fold)
    }

    func testTheMenuIsTheOwnersChoiceWhileItFits() {
        XCTAssertEqual(layout(956), WideLayout(rail: false, menuFits: true))
        XCTAssertEqual(layout(956, expanded: false), WideLayout(rail: true, menuFits: true))
    }

    func testTheMenuGivesWayToItsRail() {
        // 322 + 400 = 722: under it the menu is its rail, expanded only over the page when asked.
        XCTAssertEqual(layout(722), WideLayout(rail: false, menuFits: true))
        XCTAssertEqual(layout(721), WideLayout(rail: true, menuFits: false))
    }

    func testTheMenuYieldsToATrailingSidePanelAndExpandsBack() {
        // iPhone Duo unfolded (center fold claims the right half for the side panel): the left half fits rail + chat,
        // never expanded menu + chat, even at the narrowest dragged menu width (240 pt).
        XCTAssertEqual(layout(920, panel: false, fold: true), WideLayout(rail: false, menuFits: true))
        XCTAssertEqual(layout(920, panel: true, fold: true), WideLayout(rail: true, menuFits: false))
        XCTAssertEqual(layout(920, menu: 240, panel: true, fold: true), WideLayout(rail: true, menuFits: false))
        // Once the panel closes, the owner's choice holds again.
        XCTAssertEqual(layout(920, expanded: true, panel: false, fold: true), WideLayout(rail: false, menuFits: true))
        XCTAssertEqual(layout(920, expanded: false, panel: false, fold: true), WideLayout(rail: true, menuFits: true))

        // Non-Duo wide phone (e.g. Pro Max landscape, 956 pt): 322 + 400 + 380 = 1102 > 956 (and 240 + 780 = 1020 > 956).
        XCTAssertEqual(layout(956, panel: true, fold: false), WideLayout(rail: true, menuFits: false))
        XCTAssertEqual(layout(956, menu: 240, panel: true, fold: false), WideLayout(rail: true, menuFits: false))
        // Ultra-wide window (>= 1102 pt): room for all three columns side by side.
        XCTAssertEqual(layout(1102, panel: true, fold: false), WideLayout(rail: false, menuFits: true))
    }
}
