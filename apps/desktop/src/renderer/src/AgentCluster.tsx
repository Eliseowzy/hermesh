import { AgentLogo, AgentTile } from "@hermesh/ui";

const at: Record<number, [number, number][]> = {
  2: [[0, 0], [1, 1]],
  3: [[0, 0], [1, 0], [0.5, 1]],
  4: [[0, 0], [1, 0], [0, 1], [1, 1]],
};

/**
 * Several agents on one tile, as a folder of apps (docs/session-import.md §2.1): two logos on a
 * diagonal, three in a triangle, four in a grid; one agent is its own tile.
 */
export function AgentCluster({ agents, size }: { agents: string[]; size: number }) {
  if (agents.length < 2) return <AgentTile agent={agents[0] ?? ""} size={size} />;
  const shown = agents.slice(0, 4);
  const cell = Math.round(size * 0.4), pad = Math.round(size * 0.11), span = size - 2 * pad - cell;
  return (
    <span
      aria-hidden="true"
      style={{
        position: "relative", width: size, height: size, borderRadius: size * 0.26, background: "#fff", flex: "none", display: "block",
        boxShadow: "0 0 0 .5px rgba(0,0,0,.1), 0 1px 2px rgba(0,0,0,.08)",
      }}
    >
      {shown.map((a, i) => (
        <span key={a + i} style={{ position: "absolute", left: pad + at[shown.length][i][0] * span, top: pad + at[shown.length][i][1] * span, lineHeight: 0 }}>
          <AgentLogo agent={a} size={cell} />
        </span>
      ))}
    </span>
  );
}
