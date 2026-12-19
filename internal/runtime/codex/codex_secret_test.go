package codex

import (
	"context"
	"testing"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// K7: Multi-question item/tool/requestUserInput containing any isSecret:true question
// must never bundle secret questions into RUNTIME_REQUEST_KIND_USER_INPUT. Non-secret
// questions are asked via USER_INPUT and each secret question is asked individually
// via RUNTIME_REQUEST_KIND_SECRET_INPUT.
func TestMultiQuestionIsSecretSplitIntoSecretInput(t *testing.T) {
	t.Run("MixedNonSecretAndSecretQuestions", func(t *testing.T) {
		sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "")
		var gateCalls []runtime.ToolGateRequest
		sc.setAnswer(func(_ context.Context, req runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
			gateCalls = append(gateCalls, req)
			switch req.Kind {
			case sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT:
				return runtime.ToolGateResult{
					Allowed: true,
					Answers: map[string]*sessionv1.QuestionAnswer{
						"q1": {CustomText: "production"},
					},
				}, nil
			case sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_SECRET_INPUT:
				return runtime.ToolGateResult{
					Allowed:     true,
					SecretValue: "sk-live-secret-999",
				}, nil
			default:
				t.Fatalf("unexpected gate kind %v", req.Kind)
				return runtime.ToolGateResult{}, nil
			}
		})

		sc.turn(
			send(77, "item/tool/requestUserInput", map[string]any{
				"threadId": "th_1", "turnId": "turn_1", "itemId": "ask_multi_secret", "isBlocking": true, "autoResolutionMs": nil,
				"questions": []any{
					map[string]any{"id": "q1", "header": "Env", "question": "Which environment?", "isOther": true, "isSecret": false, "options": nil},
					map[string]any{"id": "q2", "header": "Secret", "question": "API token?", "isOther": true, "isSecret": true, "options": nil},
				},
			}),
			await(77),
		)

		if len(gateCalls) != 2 {
			t.Fatalf("expected 2 gate calls (USER_INPUT then SECRET_INPUT), got %d: %+v", len(gateCalls), gateCalls)
		}
		if gateCalls[0].Kind != sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT {
			t.Fatalf("gate call 0 kind = %v, want USER_INPUT", gateCalls[0].Kind)
		}
		qs := gateCalls[0].UserInput.GetQuestions()
		if len(qs) != 1 || qs[0].GetId() != "q1" {
			t.Fatalf("USER_INPUT questions = %+v, want only q1", qs)
		}
		if gateCalls[1].Kind != sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_SECRET_INPUT || gateCalls[1].Secret == nil {
			t.Fatalf("gate call 1 = %+v, want SECRET_INPUT with payload", gateCalls[1])
		}
		if gateCalls[1].Secret.GetLabel() != "Secret" || gateCalls[1].Secret.GetReason() != "API token?" {
			t.Fatalf("unexpected SECRET_INPUT payload: %+v", gateCalls[1].Secret)
		}
		jsonEq(t, sc.answerTo("77")["result"], `{"answers":{"q1":{"answers":["production"]},"q2":{"answers":["sk-live-secret-999"]}}}`)
	})

	t.Run("MultipleSecretQuestionsWithoutNonSecret", func(t *testing.T) {
		sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "")
		var gateCalls []runtime.ToolGateRequest
		sc.setAnswer(func(_ context.Context, req runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
			gateCalls = append(gateCalls, req)
			if req.Kind != sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_SECRET_INPUT {
				t.Fatalf("expected SECRET_INPUT, got %v", req.Kind)
			}
			return runtime.ToolGateResult{
				Allowed:     true,
				SecretValue: "sec_" + req.Secret.GetLabel(),
			}, nil
		})

		sc.turn(
			send(78, "item/tool/requestUserInput", map[string]any{
				"threadId": "th_1", "turnId": "turn_1", "itemId": "ask_two_secrets", "isBlocking": true, "autoResolutionMs": nil,
				"questions": []any{
					map[string]any{"id": "s1", "header": "KeyA", "question": "First key?", "isOther": true, "isSecret": true, "options": nil},
					map[string]any{"id": "s2", "header": "KeyB", "question": "Second key?", "isOther": true, "isSecret": true, "options": nil},
				},
			}),
			await(78),
		)

		if len(gateCalls) != 2 {
			t.Fatalf("expected 2 SECRET_INPUT gate calls, got %d", len(gateCalls))
		}
		jsonEq(t, sc.answerTo("78")["result"], `{"answers":{"s1":{"answers":["sec_KeyA"]},"s2":{"answers":["sec_KeyB"]}}}`)
	})
}
