package herlink

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

func TestEvalMeshCatalog(t *testing.T) {
	if os.Getenv("HERMESH_DUMP_MESH_CATALOG") != "1" {
		return
	}
	g := group()
	g.Environment = formatEnvironment(topology{
		Machines: []topoMachine{
			{
				Name:     "HomeBook",
				Platform: "darwin/arm64",
				Local:    true,
				Agents:   []string{"codex", "claude"},
				Projects: []topoProject{{Address: "HomeBook/core-service", Workspace: "worktree", Repo: true}},
			},
			{
				Name:     "homemini",
				Platform: "darwin/arm64",
				Agents:   []string{"codex", "claude"},
				Projects: []topoProject{{Address: "homemini/api-gateway", Workspace: "worktree", Repo: true}},
			},
		},
	})
	b, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("HERMESH_MESH_CATALOG_JSON:" + string(b))
}
