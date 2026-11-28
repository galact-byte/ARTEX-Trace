package llmrec

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/Autumn-27/norma/llm"
)

func TestBudgetEarlyStreamExitRetainsUnknownUsage(t *testing.T) {
	pg, id, r := recorderBudgetFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":3}}\n\ndata: [DONE]\n\n")
	})
	if err := pg.SetTokenBudget(id, 10000); err != nil {
		t.Fatal(err)
	}
	seen := false
	for event, err := range r.Stream(WithTaskID(context.Background(), strconv.FormatInt(id, 10)), llm.CompletionRequest{}) {
		if err != nil {
			t.Fatal(err)
		}
		if event.Type == llm.SETextDelta {
			seen = true
			break
		}
	}
	if !seen {
		t.Fatal("provider did not deliver a real text delta")
	}
	state, err := pg.TokenBudget(id, BudgetOwner())
	if err != nil {
		t.Fatal(err)
	}
	if state.Uncertain <= 0 {
		t.Fatalf("early exit without context cancellation lost unknown usage: %+v", state)
	}
}

type panickingProvider struct{ completeProvider }

func (panickingProvider) Complete(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	panic("fixture provider panic")
}

func TestBudgetProviderPanicRetainsUnknownUsage(t *testing.T) {
	pg, id, r := recorderBudgetFixture(t, func(http.ResponseWriter, *http.Request) {})
	if err := pg.SetTokenBudget(id, 10000); err != nil {
		t.Fatal(err)
	}
	r.inner = panickingProvider{}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("provider panic was swallowed")
			}
		}()
		_, _, _, _ = r.Complete(WithTaskID(context.Background(), strconv.FormatInt(id, 10)), llm.CompletionRequest{})
	}()
	state, err := pg.TokenBudget(id, BudgetOwner())
	if err != nil {
		t.Fatal(err)
	}
	if state.Uncertain <= 0 {
		t.Fatalf("panic left a forever-running reservation: %+v", state)
	}
}
