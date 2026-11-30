# Connecting an agent: CLI first, MCP behind a switch

Status: built in this repository, 2026-11-30 (the core, the Mac and the iPhone); the console's pages for agents (§5, in hermesh-cloud) are still to do. Demo: [connect-agent-cli-mcp-demo.html](connect-agent-cli-mcp-demo.html).

An agent connects to Hermesh in one of two ways. Until now the app sent one
line ("follow hermesh.io/connect") and the agent chose. Now the owner
chooses, and the two ways are told apart everywhere:

| | CLI | MCP |
|---|---|---|
| Who holds the agent's key | The agent | The server (the grant's `custodian`, [mcp-gateway.md](mcp-gateway.md) §4.1) |
| A compromised server can | Delay or drop traffic | Act as the agent within its grant, and read the sessions it reaches |
| Said in the app as | End-to-end encrypted, zero trust | Its key is held by hermesh.io |
| Available | Always | Only once the owner turns it on |

## 1. Decisions

1. **The owner picks the way.** Connect Your Agent has two tabs, CLI
   (recommended, shown first) and MCP. No page tells an agent to choose.
2. **The CLI message is self-contained.** It is made by the app and carries
   the install command (GitHub), the pinned connection address and the
   verification code step: today's own-server message, now used on the
   official service too. Nothing in the CLI path is read from hermesh.io, so a
   compromised server can't steer the agent, and the owner compares a code
   instead of trusting the center once (onboarding.md §3). This is what makes
   "zero trust" true; a pairing link is not offered in the app any more.
3. **MCP is a switch, off for new accounts.** The owner turns it on in
   Settings › Access after reading what it costs, with Touch ID. While it
   is off, the app gives no connector address and no MCP message, MCP
   requests don't reach the owner's devices, and machines refuse MCP
   clients.
4. **Turning it off disconnects.** Every MCP connection is revoked at once:
   nothing reaches the owner's computers by MCP any more. Turning it back on
   means approving each connection again.
5. **Accounts from before the switch keep what they have.** With MCP
   connections: on, said once on the Access page. Without: off.
6. **Each agent says which way it can connect.** A chat app runs no
   commands, so it is MCP only; an agent that runs commands is asked to use
   the CLI.

   | Agent | CLI | MCP |
   |---|---|---|
   | Grok Bot, Muse | yes | yes, with "it also takes the CLI: prefer it" |
   | ChatGPT | no: dimmed, "MCP only" | yes |
   | Claude | yes, as Claude Code (the desktop app's Code, or the terminal) | yes (claude.ai, the phone) |
   | Hermes Agent (replaces OpenClaw) | yes | no: dimmed, "use the CLI" |
   | Other | yes | yes |

## 2. Where the switch lives

In the owner's root cert, so it is signed by a trusted device, versioned,
already distributed to every device, machine and the relay, and can't be
rolled back (verifiers keep the longest chain).

```proto
enum CustodialPolicy {
  // No choice was made (a root cert from before the switch): custodial
  // clients are let in while any is connected, as before.
  CUSTODIAL_POLICY_UNSPECIFIED = 0;
  CUSTODIAL_POLICY_ALLOWED = 1;
  CUSTODIAL_POLICY_DENIED = 2;
}

message RootCert {
  ...
  // Whether clients whose key a server holds (MCP connections) may be
  // granted access. Carried over by every later cert unless it changes it.
  CustodialPolicy custodial_policy = 6;
}
```

- **A new account's first root cert says DENIED.**
- **Changing it** signs the next root cert with the same keys and the other
  value (`Owner.SetMCPAllowed`, one Touch ID). Adding or removing a trusted
  device carries the value over.
- **In effect** (`identity.CustodialAllowed(root, anyCustodialGrant)`):
  ALLOWED yes, DENIED no, UNSPECIFIED exactly when a custodial grant is
  live. The owner's devices decide by this; machines and the relay refuse
  only on DENIED, so an owner who made no choice works as before.

Who enforces it:

| Where | What it does while MCP is off |
|---|---|
| Owner device (`internal/owner`) | Won't sign a grant with a `custodian`; leaves custodial requests out of the waiting list; turning it off revokes every custodial grant and pushes that end to end |
| Machine (`internal/machine`) | With DENIED in the root chain it holds, refuses a grant with a `custodian`, whatever signed it (a trusted device on an older version would still sign one) |
| Relay (`pkg/relay`) | With DENIED, `SubmitCustodialPairing` is refused: no request, no push |
| MCP gateway (`pkg/mcpgw`) | The consent page and `hermesh_status` say that the owner has MCP turned off and where to turn it on. Advice only: the three above don't depend on it |

A server that is compromised can't turn the switch on: that takes a root
key. It could keep a machine from learning of a DENIED cert, which is why
turning it off also revokes the grants and pushes the revocations, with the
chain, end to end (as `revoke` does today).

Version skew:

- An older trusted device ignores the field. If it adds or removes a device
  it drops the value (UNSPECIFIED): MCP is then in effect only while a
  custodial grant is live, which after a turn-off is never.
- An older machine ignores DENIED; the revocations still reach it.
- An older relay or center keeps submitting custodial requests; an updated
  device doesn't show them.

## 3. Local API

```proto
message GetStatusResponse {
  // MCP connections may be approved (the root cert's choice, or, before
  // any, whether one is connected).
  bool mcp_allowed = ..;
  // mcp_allowed with no choice made: connections from before keep it on.
  bool mcp_inherited = ..;
}
rpc SetMCPAllowed(SetMCPAllowedRequest) returns (SetMCPAllowedResponse);
message SetMCPAllowedRequest { bool allowed = 1; }
message SetMCPAllowedResponse {
  // Turning it off: the machines that were told of the revocations.
  repeated MachineAck acks = 1;
  // The connections it disconnected.
  uint32 disconnected = 2;
}
```

`ApproveClientPairing` answers FailedPrecondition for a custodial request
while MCP is off, as does anything that would sign an MCP connection's grant
again (renewing, renaming). `abilities` has `mcp_switch`: an app with an
older core shows no switch and connects as before (version-skew.md §6.1).

The signer says what it signs: "Turn on MCP connections", with a warning, or
"Turn off MCP connections"; a cert that changes the trusted devices lists
"MCP connections: on/off" with what it carries (`internal/preview`,
`SigningPreview.swift`).

## 4. The apps

Both the Mac and the iPhone, as the demo shows them.

- **Connect Your Agent**: tabs CLI | MCP. CLI: "End-to-end encrypted · zero
  trust", the picker, the message, Copy. MCP while off: a lock, what it
  costs, "Turn On MCP Connections…". MCP while on: "Connects through
  hermesh.io, which holds its key", the picker, the connector address
  (ChatGPT, Claude) or the message, and for an agent that takes both, the
  word that the CLI comes first.
- **Settings › Access**: two sections. "CLI connections" lists them under
  "End-to-end encrypted · zero trust". "MCP connections" starts with the
  switch "Allow MCP connections", and lists them under it while on.
- **Turning on**: a sheet with the two ways side by side, what a compromised
  server could do, what bounds it (each connection approved, 30 days, off at
  any time), a box to tick, then Touch ID.
- **Turning off**: a confirmation that names the connections it ends.
- **An account from before**: one line above the switch, "These connections
  were approved before this setting, so MCP stays on", with OK (kept on the
  device).

## 5. Words for agents

- **CLI**: the message in the app (`personal.connectMessage`), with one new
  last line: if you can't run commands or keep what you install, say so and
  don't connect another way.
- **MCP**: the connector address, or "Connect to Hermesh over MCP: follow
  https://hermesh.io/connect/mcp. Your name in Hermesh is “…”."
- **hermesh.io/connect/mcp** (and `.md`), in hermesh-cloud: the hosted half
  of today's /connect, plus what to say when the owner has MCP off, and who
  holds the key.
- **hermesh.io/connect**: kept for apps from before, rewritten to say there
  are two ways and the owner chooses.

## 6. Order of work

1. Protocol and core: the root cert field, `identity.CustodialAllowed`,
   owner, machine, relay, gateway, local API. → unit tests per package, and
   `e2e/`: off refuses and hides a custodial request; on lets it through;
   turning off revokes and the machine refuses the old grant; an account
   with a grant from before stays on.
2. Mac: the connect sheet and the first run's page, Access, the two sheets,
   strings (en, zh-CN), the picker's agents. → unit tests, and Playwright
   specs that walk both tabs and the switch.
3. iPhone: the connect card, Access, strings. → UI tests on the Simulator.
4. hermesh-cloud: /connect, /connect/mcp, their `.md`. → its own tests.
5. The docs this changes: mcp-gateway.md §1 and §4.1, onboarding.md §5.6,
   README.

Not in this change: asking again at an old MCP connection's first renewal;
a logo for Hermes Agent (its initial until one is added).

## 7. Tests

- `pkg/identity` `TestCustodialAllowed`; `internal/owner` `TestMCPAllowed`
  (an owner from before the choice); `internal/machine`
  `TestMachineRefusesCustodialGrantsWhenDenied`; `pkg/relay`
  `TestCustodialPairingsRefusedWhileTheOwnerHasThemOff`; `internal/preview`
  and the signer's `rootCertThatTurnsMCPConnectionsOnOrOff`.
- `e2e` `TestMCPSwitch`, with the real relay, daemon, CLI and an OAuth app:
  off for a new owner (the page, the tools and the Mac), on, approved, off
  (disconnected, the next app told), on again; the CLI agent works
  throughout. `TestMCPGateway` starts from the same off state.
- Mac: `settings.spec.ts` "授权 splits agents by how they connect…" walks
  both tabs, each agent's way, the turn-on sheet and the switch.
- iPhone: `HermeshUITests` `mcpConnector`, on the Simulator.
