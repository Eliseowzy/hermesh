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
    let machines = [emptyLocal, readyRemote]

    #expect(pickAgentMachine(machines, lastMachineID: "m-local")?.machineID == "m-mini")
    #expect(pickAgentMachine(machines, askedMachineID: "m-local", lastMachineID: "m-mini")?.machineID == "m-local")

    let empty = AgentPresence(ready: [], signedOut: [], known: true)
    #expect(hasAnyReadyAgent(machines: machines, currentMachineID: "m-local", currentPresence: empty))
    #expect(allReachableAgentsKnown(machines: machines, currentMachineID: "m-local", currentPresence: empty))
    #expect(!hasAnyReadyAgent(machines: [emptyLocal], currentMachineID: "m-local", currentPresence: empty))
}
