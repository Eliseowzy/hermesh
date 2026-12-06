import Foundation
import HermeshProto
import Testing
@testable import HermeshSessions

private func migMachine(
    _ id: String,
    name: String? = nil,
    online: Bool = true,
    local: Bool = false,
    paused: Bool = false,
    abilities: [String] = ["session_quotes", "session_migration", "git"],
    agents: [String] = ["claude", "codex"],
    diskFreeBytes: UInt64 = migrationMinFreeBytes * 20
) -> Hermesh_Local_V1_Machine {
    .with {
        $0.machineID = id
        $0.machineName = name ?? id
        $0.online = online
        $0.local = local
        $0.status = .with {
            $0.paused = paused
            $0.abilities = abilities
            $0.diskFreeBytes = diskFreeBytes
            $0.agents = agents.map { a in
                .with {
                    $0.name = a
                    $0.available = true
                    $0.loggedIn = true
                }
            }
        }
    }
}

private func migProject(
    _ machineID: String,
    _ projectID: String,
    remote: String = "github.com/hermeshai/hermesh",
    repo: Bool = true
) -> Hermesh_Local_V1_Project {
    .with {
        $0.machineID = machineID
        $0.projectID = projectID
        $0.repo = repo
        if !remote.isEmpty {
            $0.repoIdentity = .with { $0.canonicalRemote = remote }
        }
    }
}

@Test func evaluateMigrationTargetAndContinueOnMenuParity() {
    let mac = migMachine("m_mac", name: "Mac mini", local: true)
    let dev = migMachine("m_dev", name: "Linux Studio", agents: ["codex"])
    let noProj = migMachine("m_noproj", name: "Cloud Empty")
    let offline = migMachine("m_off", name: "Home Box", online: false)
    let projects = [
        migProject("m_mac", "hermesh"),
        migProject("m_dev", "hermesh-dev"),
        migProject("m_off", "hermesh"),
    ]

    let idleCodex = session("s1", .idle, project: "hermesh", agent: "codex", machine: "m_mac")
    #expect(evaluateMigrationTarget(idleCodex, targetMachine: dev, sourceMachine: mac, projects: projects) == .ready(targetProjectID: "hermesh-dev"))

    let runningClaude = session("s2", .running, project: "hermesh", agent: "claude", machine: "m_mac")
    #expect(
        evaluateMigrationTarget(runningClaude, targetMachine: dev, sourceMachine: mac, projects: projects)
        == .resolve(MigrationResolveDetails(
            targetProjectID: "hermesh-dev",
            needsAgentSwitch: true,
            fallbackAgents: ["codex"],
            isRunning: true,
            isWaitingInput: false
        ))
    )

    let menu = evaluateContinueOnMenu(idleCodex, machines: [mac, offline, noProj, dev], projects: projects)
    guard case .submenu(let targets) = menu else {
        Issue.record("expected submenu")
        return
    }
    #expect(targets.map(\.machine.machineID) == ["m_noproj", "m_dev"])
    #expect(targets[0].preflight == .blocked(.projectMissing(projectID: "hermesh")))
    #expect(targets[1].preflight == .ready(targetProjectID: "hermesh-dev"))

    #expect(evaluateContinueOnMenu(idleCodex, machines: [mac, offline], projects: projects) == .disabled(.noOnlineEnvironment))
    #expect(evaluateContinueOnMenu(idleCodex, machines: [mac], projects: projects) == .hidden)
}
