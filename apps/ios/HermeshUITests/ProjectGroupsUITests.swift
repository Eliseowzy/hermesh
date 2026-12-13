import XCTest

/// Project groups on the iPhone (docs/project-groups.md), as a person uses them, in Chinese, on work-mac
/// (otherMacThreads in e2e/desktop_test.go): its ~/code holds two repositories, recent-app and mono, with the
/// scripted agent there. Add a Project offers ~/code as a group of both; a session takes one of them, the other is
/// added once it is idle, and each turn's changes are under its repository.
///
///     HERMESH_IPHONE_E2E=1 HERMESH_IPHONE_GREP=testProjectGroups go test ./e2e -run TestIPhone -v -timeout 40m
extension HermeshUITests {
    @objc func testProjectGroups() throws {
        try join()
        openMenu()
        let place = app.buttons["new-session-place"]
        XCTAssertTrue(place.waitForExistence(timeout: 10))
        press(place)
        XCTAssertTrue(app.descendants(matching: .any)["new-session-title"].waitForExistence(timeout: 10))
        tap("thread-machine")
        tap("machine-work-mac")
        XCTAssertTrue(app.descendants(matching: .any)["connection-line"].firstMatch.waitForNonExistence(timeout: 60), "work-mac connected")

        // Add a Project, ~/code: not a repository, but two inside it, so it can be made a group of them.
        tap("thread-project")
        let addProject = app.buttons["thread-add-project"]
        XCTAssertTrue(addProject.waitForExistence(timeout: 10))
        XCTAssertTrue(waitUntil(timeout: 30) { addProject.isEnabled }, "Add Project, once work-mac answers")
        press(addProject)
        XCTAssertTrue(app.navigationBars["添加项目"].waitForExistence(timeout: 10))
        tap("browse-folders")
        tap("type-path", timeout: 30)
        let pathField = app.alerts.textFields.firstMatch
        XCTAssertTrue(pathField.waitForExistence(timeout: 10))
        pathField.typeText("~/code")
        tapSettled(app.alerts.buttons["前往"])
        XCTAssertTrue(app.buttons["folder-mono"].waitForExistence(timeout: 30), "the folders in ~/code")
        tap("choose-folder")
        let makeGroup = app.buttons["add-project-make-group"]
        XCTAssertTrue(makeGroup.waitForExistence(timeout: 30), "offered as a group")
        XCTAssertTrue(text("里面有 2 个 Git 仓库").exists, "how many it holds")
        groupShot("group-add-project")
        makeGroup.tap()

        // New Project Group: named after the folder, both repositories chosen, each to be added as a project.
        XCTAssertTrue(app.navigationBars["新建项目组"].waitForExistence(timeout: 10))
        let mono = app.buttons["add-group-repo-code-mono"], recent = app.buttons["add-group-repo-code-recent-app"]
        XCTAssertTrue(mono.waitForExistence(timeout: 30), "the repositories in ~/code")
        XCTAssertTrue(recent.exists)
        XCTAssertTrue(mono.isSelected && recent.isSelected, "all chosen")
        XCTAssertTrue(mono.label.contains("新项目"), mono.label)
        XCTAssertEqual(app.textFields["add-group-name"].value as? String, "code")
        groupShot("group-new")
        tap("add-group-confirm")
        XCTAssertTrue(toast(containing: "已添加项目组「code」"))

        // The new session takes the group: both repositories, each from its own default branch.
        XCTAssertTrue(waitUntil(timeout: 20) { self.app.buttons["thread-project"].label.contains("code") }, app.buttons["thread-project"].label)
        let repos = app.buttons["group-repos"]
        XCTAssertTrue(repos.waitForExistence(timeout: 20), "which repositories")
        XCTAssertTrue(repos.label.contains("仓库 2/2"), repos.label)
        XCTAssertTrue(app.buttons["thread-branch"].label.contains("基于 默认分支"), app.buttons["thread-branch"].label)
        // This one only in mono.
        repos.tap()
        // A menu's items carry their labels, not their identifiers.
        let recentItem = app.buttons["code-recent-app"].firstMatch
        XCTAssertTrue(recentItem.waitForExistence(timeout: 10), "recent-app in the menu")
        groupShot("group-repos-menu")
        recentItem.tap()
        XCTAssertTrue(waitUntil(timeout: 10) { repos.label.contains("仓库 1/2") }, repos.label)
        tap("thread-branch")
        XCTAssertTrue(app.buttons["默认分支"].waitForExistence(timeout: 10), "the default branch first")
        groupShot("group-branch-menu")
        app.buttons["默认分支"].tap()
        let box = app.descendants(matching: .any)["thread-composer"].firstMatch
        XCTAssertTrue(box.waitForExistence(timeout: 10))
        box.tap()
        tap("thread-model")
        let search = app.searchFields.firstMatch
        XCTAssertTrue(search.waitForExistence(timeout: 10))
        search.tap()
        search.typeText("fast")
        tap("model-scripted-fast", timeout: 30)
        groupShot("group-composer")
        groupSend("write mono/order.txt note\nsay mono_done")

        // Its worktree: a branch in one repository, named on opening.
        let workspace = app.buttons["thread-workspace"]
        XCTAssertTrue(workspace.waitForExistence(timeout: 30), "where it works")
        XCTAssertTrue(waitUntil(timeout: 30) { workspace.label.contains("在 1 个仓库里新建了分支") }, workspace.label)
        XCTAssertTrue(groupReply("mono_done").waitForExistence(timeout: 60), "the first turn's reply")
        workspace.tap()
        XCTAssertTrue(app.descendants(matching: .any)["thread-workspace-details"].firstMatch.waitForExistence(timeout: 10))
        XCTAssertTrue(text("code-mono").exists, "the repository by its project")
        XCTAssertTrue(text("mono · 基于 ").exists, "where it is mounted, and its base")
        XCTAssertFalse(text("code-recent-app").exists, "not the other")
        groupShot("group-workspace")
        workspace.tap()

        // Idle: the other repository added from the session's menu.
        tap("session-more")
        let addRepo = app.buttons["添加仓库"].firstMatch
        XCTAssertTrue(addRepo.waitForExistence(timeout: 10), "Add Repository in the session's menu")
        XCTAssertTrue(waitUntil(timeout: 20) { addRepo.isEnabled }, "Add Repository, once the session is idle")
        addRepo.tap()
        let recentRepo = app.buttons["code-recent-app"].firstMatch
        XCTAssertTrue(recentRepo.waitForExistence(timeout: 10), "recent-app to add")
        groupShot("group-add-repo")
        recentRepo.tap()
        XCTAssertTrue(toast(containing: "已添加 code-recent-app，agent 下一轮会收到说明"))
        groupSend("write recent-app/form.txt note\nsay recent_done")
        XCTAssertTrue(groupReply("recent_done").waitForExistence(timeout: 60), "the second turn's reply")

        // The session's changes, from the workspace capsule over the box: both turns', under the repository they are in.
        tap("session-git-capsule-changes", timeout: 30)
        XCTAssertTrue(app.descendants(matching: .any)["changes-repo-code-mono"].firstMatch.waitForExistence(timeout: 20), "the first repository")
        XCTAssertTrue(app.descendants(matching: .any)["changes-repo-code-recent-app"].firstMatch.exists, "the second repository")
        XCTAssertTrue(app.buttons["changes-row-recent-app/form.txt"].firstMatch.exists || app.buttons.matching(NSPredicate(format: "identifier CONTAINS 'form.txt'")).firstMatch.exists, "the second's file")
        groupShot("group-changes")
        tap("close")

        // The group's page in the environment's projects: its root folder and both repositories, in new sessions.
        openMachines()
        tap("machine-work-mac")
        reach("env-projects")
        tap("env-projects")
        let group = app.buttons["project-code"]
        XCTAssertTrue(group.waitForExistence(timeout: 20), "the group among its projects")
        XCTAssertTrue(group.label.contains("2 个仓库"), group.label)
        groupShot("group-projects")
        group.tap()
        XCTAssertTrue(app.descendants(matching: .any)["group-member-code-mono"].firstMatch.waitForExistence(timeout: 10))
        XCTAssertTrue(app.descendants(matching: .any)["group-member-code-recent-app"].firstMatch.exists)
        XCTAssertTrue(app.buttons["group-remove"].exists || app.descendants(matching: .any)["group-remove"].firstMatch.exists)
        groupShot("group-page")
    }

    private func groupSend(_ s: String) {
        let box = app.descendants(matching: .any)["thread-composer"].firstMatch
        XCTAssertTrue(box.waitForExistence(timeout: 10))
        box.tap()
        box.typeText(s)
        let send = app.buttons["thread-send"]
        XCTAssertTrue(waitUntil { send.isEnabled }, "Send ready")
        press(send)
    }

    private func groupReply(_ s: String) -> XCUIElement {
        app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@ AND NOT (label CONTAINS 'say ')", s)).firstMatch
    }

    private func groupShot(_ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }
}
