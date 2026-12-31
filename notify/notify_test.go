package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNotifyPostsEventJSON(t *testing.T) {
	got := make(chan Event, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected request %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		var ev Event
		if err := json.NewDecoder(r.Body).Decode(&ev); err != nil {
			t.Errorf("decode event: %v", err)
		}
		got <- ev
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	n := New(srv.URL)
	n.Notify(context.Background(), "campaign.completed", map[string]any{"campaign_id": 7, "solved": 2})
	select {
	case ev := <-got:
		if ev.Event != "campaign.completed" || ev.Time == "" {
			t.Fatalf("unexpected event: %+v", ev)
		}
		if ev.Data["campaign_id"] != float64(7) || ev.Data["solved"] != float64(2) {
			t.Fatalf("unexpected data: %+v", ev.Data)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("webhook was not delivered")
	}
}

func TestNilNotifierIsSafe(t *testing.T) {
	var n *Notifier
	if n.Enabled() {
		t.Fatal("nil notifier must be disabled")
	}
	n.Notify(context.Background(), "x", nil)
}
