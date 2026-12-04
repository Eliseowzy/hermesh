import Foundation
import HermeshProto
import Testing
@testable import HermeshSessions

@Test func agentPresenceOrdersReadyAndSignedOutProviders() {
    let claude = Hermesh_Session_V1_ProviderInstance.with {
        $0.instanceID = "claude"; $0.enabled = true; $0.installed = true; $0.authenticated = true
    }
    let cursor = Hermesh_Session_V1_ProviderInstance.with {
        $0.instanceID = "cursor"; $0.enabled = true; $0.installed = true; $0.authenticated = true
    }
    let deepseek = Hermesh_Session_V1_ProviderInstance.with {
        $0.instanceID = "deepseek"; $0.enabled = true; $0.installed = true; $0.authenticated = true
    }
    let geminiSignedOut = Hermesh_Session_V1_ProviderInstance.with {
        $0.instanceID = "gemini"; $0.enabled = true; $0.installed = true; $0.authenticated = false
    }
    let her = Hermesh_Session_V1_ProviderInstance.with {
        $0.instanceID = herAgent; $0.enabled = true; $0.installed = true; $0.authenticated = true
    }
    let missing = Hermesh_Session_V1_ProviderInstance.with {
        $0.instanceID = "codex"; $0.enabled = true; $0.installed = false; $0.authenticated = false
    }

    let live = agentPresenceOf(
        providers: [deepseek, her, geminiSignedOut, cursor, missing, claude],
        providersKnown: true,
        activeProviderID: "cursor"
    )
    #expect(live == AgentPresence(ready: ["cursor", "claude", "deepseek"], signedOut: ["gemini"], known: true))

    let signedOutOnly = agentPresenceOf(providers: [her, geminiSignedOut], providersKnown: true)
    #expect(signedOutOnly == AgentPresence(ready: [], signedOut: ["gemini"], known: true))

    let fromStatus = agentPresenceOf(
        providers: [],
        providersKnown: false,
        machineAgents: [
            .with { $0.name = "kimi"; $0.available = true; $0.loggedIn = true },
            .with { $0.name = "gemini"; $0.available = true; $0.loggedIn = true },
            .with { $0.name = "claude"; $0.available = true; $0.loggedIn = false },
        ],
        activeProviderID: "kimi"
    )
    #expect(fromStatus == AgentPresence(ready: ["kimi", "gemini"], signedOut: ["claude"], known: true))

    let checking = agentPresenceOf(
        providers: [],
        providersKnown: false,
        machineAgents: [.with { $0.name = "claude"; $0.available = false; $0.checking = true }]
    )
    #expect(checking == AgentPresence(ready: [], signedOut: [], known: false))
}

@Test func pickAgentMachinePrefersReadyRemoteOverEmptyLocal() {
    let emptyLocal = Hermesh_Local_V1_Machine.with {
        $0.machineID = "m-local"
        $0.local = true
        $0.online = true
        $0.status = .with {
            $0.agents = [.with { $0.name = "claude"; $0.available = false; $0.checking = false }]
        }
    }
    let readyRemote = Hermesh_Local_V1_Machine.with {
        $0.machineID = "m-mini"
        $0.local = false
        $0.online = true
        $0.status = .with {
            $0.agents = [.with { $0.name = "codex"; $0.available = true; $0.loggedIn = true }]
        }
    }
    let offlineSignedOut = Hermesh_Local_V1_Machine.with {
        $0.machineID = "m-devbox"
        $0.local = false
        $0.online = false
        $0.status = .with {
            $0.agents = [.with { $0.name = "claude"; $0.available = true; $0.loggedIn = false; $0.checking = false }]
        }
    }
    let machines = [emptyLocal, readyRemote, offlineSignedOut]

    #expect(pickAgentMachine(machines)?.machineID == "m-mini")
    #expect(pickAgentMachine(machines, lastMachineID: "m-local")?.machineID == "m-local")
    #expect(pickAgentMachine(machines, lastMachineID: "m-devbox")?.machineID == "m-devbox")
    #expect(pickAgentMachine(machines, lastMachineID: "m-removed")?.machineID == "m-mini")
    #expect(pickAgentMachine(machines, askedMachineID: "m-local", lastMachineID: "m-mini")?.machineID == "m-local")

    let claudeLocal = Hermesh_Local_V1_Machine.with {
        $0.machineID = "m-claude"
        $0.local = true
        $0.online = true
        $0.status = .with {
            $0.agents = [.with { $0.name = "claude"; $0.available = true; $0.loggedIn = true }]
        }
    }
    #expect(pickAgentMachine([claudeLocal, readyRemote], preferredMachineID: "m-mini", askedAgentID: "codex", lastMachineID: "m-claude")?.machineID == "m-mini")
    #expect(pickAgentMachine([claudeLocal, readyRemote], preferredMachineID: "m-claude", askedAgentID: "codex", lastMachineID: "m-claude")?.machineID == "m-mini")

    let projects: [Hermesh_Local_V1_Project] = [
        .with { $0.machineID = "m-mini"; $0.projectID = "relay"; $0.agents = ["claude"] },
        .with { $0.machineID = "m-mini"; $0.projectID = "web" },
    ]
    #expect(projectOnMachine(projects, machineID: "m-mini", current: "", lastUsed: scratchProject, fallback: "web") == scratchProject)
    #expect(projectOnMachine(projects, machineID: "m-mini", current: "", lastUsed: nil, fallback: "web") == "web")
    #expect(projectOnMachine(projects, machineID: "m-mini", current: "", lastUsed: "relay", fallback: "web", agentID: "codex") == "web")

    let empty = AgentPresence(ready: [], signedOut: [], known: true)
    #expect(hasAnyReadyAgent(machines: machines, currentMachineID: "m-local", currentPresence: empty))
    #expect(allReachableAgentsKnown(machines: machines, currentMachineID: "m-local", currentPresence: empty))
    #expect(!hasAnyReadyAgent(machines: [emptyLocal], currentMachineID: "m-local", currentPresence: empty))
}

@Test func disabledAgentsAreHiddenFromPresenceAndLimits() {
    let fromStatus = agentPresenceOf(
        providers: [],
        providersKnown: false,
        machineAgents: [
            .with { $0.name = "claude"; $0.available = true; $0.loggedIn = true; $0.disabled = true },
            .with { $0.name = "codex"; $0.available = true; $0.loggedIn = true; $0.disabled = false },
            .with { $0.name = "cursor"; $0.available = true; $0.loggedIn = false; $0.disabled = true },
        ]
    )
    #expect(fromStatus == AgentPresence(ready: ["codex"], signedOut: [], known: true))

    let machine = Hermesh_Local_V1_Machine.with {
        $0.machineID = "m1"
        $0.status = .with {
            $0.agents = [
                .with { $0.name = "claude"; $0.available = true; $0.loggedIn = true; $0.disabled = true },
                .with { $0.name = "codex"; $0.available = true; $0.loggedIn = true; $0.disabled = false },
            ]
        }
    }
    #expect(machineReadyAgents(machine) == ["codex"])
    let limits = agentLimits([(machineID: "m1", agents: machine.status.agents)], now: Date())
    #expect(limits.map(\.agent) == ["codex"])
}
