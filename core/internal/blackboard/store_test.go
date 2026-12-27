package blackboard

import (
	"strings"
	"testing"
)

func TestBlackboardCRUDHandoffAndClearAll(t *testing.T) {
	st := NewStore()
	scope := "/repo/demo"

	if _, err := st.Set(scope, "../bad", "x", "ai", nil); err == nil {
		t.Fatal("esperava rejeição de chave com '..'")
	}
	if _, err := st.Set(scope, "big", strings.Repeat("a", MaxValueBytes+1), "ai", nil); err == nil {
		t.Fatal("esperava rejeição de valor acima do limite")
	}

	e1, err := st.Set(scope, "plan/step1", "fechar brecha L1", "claude", []string{"done"})
	if err != nil || e1.Key != "plan/step1" {
		t.Fatalf("Set falhou: %v (%+v)", err, e1)
	}
	_, err = st.Set(scope, "notes/arch", "usar relay em RAM", "claude", nil)
	if err != nil {
		t.Fatal(err)
	}

	planOnly := st.List(scope, "plan/")
	if len(planOnly) != 1 || planOnly[0].Value != "fechar brecha L1" {
		t.Fatalf("List com prefixo inesperado: %+v", planOnly)
	}

	st.RecordActivity(scope, "fs_write main.go")
	saved := st.SaveHandoff(scope, HandoffNote{
		SessionID:    "sess_1",
		Label:        "demo",
		Workspace:    scope,
		FreedomLevel: "L1_GUARDED",
		Summary:      "Implementação pronta, falta rodar testes",
		NextSteps:    []string{"rodar test_run", "revisar diff"},
		Author:       "claude",
	})
	if len(saved.Blackboard) != 2 || len(saved.RecentActivity) != 1 {
		t.Fatalf("handoff incompleto: %+v", saved)
	}

	got, ok := st.GetHandoff(scope)
	if !ok || got.Summary != saved.Summary || len(got.NextSteps) != 2 {
		t.Fatalf("GetHandoff inesperado: ok=%v got=%+v", ok, got)
	}

	if !st.Delete(scope, "notes/arch") || len(st.List(scope, "")) != 1 {
		t.Fatal("Delete não removeu entrada")
	}

	st.ClearAll()
	if _, ok := st.GetHandoff(scope); ok || len(st.List(scope, "")) != 0 {
		t.Fatal("ClearAll não zerou o estado em RAM")
	}
}
