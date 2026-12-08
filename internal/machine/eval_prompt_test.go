package machine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel"
)

func TestEvalSessionSystemPrompts(t *testing.T) {
	if os.Getenv("HERMESH_DUMP_SESSION_PROMPTS") != "1" {
		return
	}
	h := newHarness(t, DefaultLimits())
	h.n.tools.mu.Lock()
	h.n.tools.path = "/tmp/hermesh-eval-tools.sock"
	h.n.tools.mu.Unlock()

	ctx := context.Background()
	ownerRes, err := h.e.StartSession(ctx, kernel.OwnerPrincipal("owner", "Owner"), &sessionv1.StartSessionRequest{
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "fake"},
	})
	if err != nil {
		t.Fatal(err)
	}
	herPrincipal := &kernel.Principal{
		Actor:           &sessionv1.Actor{Kind: sessionv1.ActorKind_ACTOR_KIND_HER, Id: "c_her", Label: "Her"},
		AllowedProjects: []string{"*"},
		AllowedAgents:   []string{"*"},
	}
	herRes, err := h.e.StartSession(ctx, herPrincipal, &sessionv1.StartSessionRequest{
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "fake"},
	})
	if err != nil {
		t.Fatal(err)
	}

	out := map[string]string{
		"coding_owner": h.n.SessionSystemPrompt(ownerRes.Session.SessionId),
		"coding_her":   h.n.SessionSystemPrompt(herRes.Session.SessionId),
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("HERMESH_SESSION_PROMPTS_JSON:" + string(b))
}
