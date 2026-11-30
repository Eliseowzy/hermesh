import type { GetStatusResponse } from "@hermesh/proto/local";
import { kindNameBy, type ConnectMethod, type PersonalAgentKind } from "@hermesh/ui";
import { i18n } from "../../shared/i18n";

type Status = GetStatusResponse | null | undefined;

/** The official service's MCP server, the address its apps add as a connector (the iPhone's mcpConnectorURL). */
const hostedMcpUrl = "https://mcp.hermesh.io/mcp";

/**
 * A personal agent kind's name as the picker shows it, by the way it would
 * connect (by the CLI, Claude is Claude Code); @hermesh/ui names Other in
 * Chinese, for the console.
 */
export function kindName(k: PersonalAgentKind, method?: ConnectMethod): string {
  return k.id === "other" ? i18n.t("common:personal.other") : method ? kindNameBy(k, method) : k.name;
}

/** The official service, whose console has the pages for agents. */
function hosted(status: Status): boolean {
  return !!status?.hosted && URL.canParse(status.consoleUrl);
}

/**
 * What the owner pastes into an agent's chat to connect it with the CLI;
 * name is what it will be called. It is whole in itself (the install
 * command, the connection address, the verification code to compare), on the
 * official service too: nothing in it is read from a server, which is what
 * makes this way zero trust (docs/connect-methods.md §1.2).
 */
export function connectMessage(status: Status, name: string): string {
  return i18n.t("common:personal.connectMessage", { address: status?.connectAddress ?? "", name, project: `<${i18n.t("common:personal.projectArg")}>` });
}

/** The MCP server an app adds as a connector: the official one, or an own server's with its key ("" when it serves none). */
export function mcpConnectorUrl(status: Status): string {
  return hosted(status) ? hostedMcpUrl : (status?.mcpUrl ?? "");
}

/** What the owner sends an agent that adds the MCP server itself: the official service's page for agents, or an own server's address. */
export function mcpMessage(status: Status, name: string): string {
  if (hosted(status)) return i18n.t("common:personal.connectMcpLink", { url: `${new URL(status!.consoleUrl).origin}/connect/mcp`, name });
  return i18n.t("common:personal.connectMcpAddress", { url: status?.mcpUrl ?? "", name });
}

/** The server that holds an MCP connection's key, as it is named to the owner ("hermesh.io"). */
export function mcpServer(status: Status): string {
  const url = (hosted(status) ? status?.consoleUrl : status?.relayUrl) ?? "";
  return URL.canParse(url) ? new URL(url).host : url;
}

/**
 * Whether MCP connections may be approved (docs/connect-methods.md §2), and
 * whether that is the owner's to switch here: a core from before the switch
 * (docs/version-skew.md §6.1) approves them as it always did.
 */
export function mcpState(status: Status): { switchable: boolean; on: boolean; inherited: boolean } {
  if (!status?.abilities.includes("mcp_switch")) return { switchable: false, on: true, inherited: false };
  return { switchable: true, on: status.mcpAllowed, inherited: status.mcpInherited };
}
