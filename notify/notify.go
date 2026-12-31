package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/Eliahhango/Flagstone/logbuf"
)

// Event is the JSON body sent to a configured webhook.
type Event struct {
	Event string         `json:"event"`
	Time  string         `json:"time"`
	Data  map[string]any `json:"data,omitempty"`
}

// Notifier sends best-effort event webhooks without blocking solver or
// campaign loops. A nil Notifier is valid and does nothing.
type Notifier struct {
	url    string
	client *http.Client
}

func New(webhookURL string) *Notifier {
	u := strings.TrimSpace(webhookURL)
	if u == "" {
		return nil
	}
	return &Notifier{url: u, client: &http.Client{Timeout: 5 * time.Second}}
}

func (n *Notifier) Enabled() bool { return n != nil && n.url != "" }

// Notify queues one webhook POST. Delivery failures are logged, never returned,
// so a broken notification endpoint cannot stop a run or campaign.
func (n *Notifier) Notify(_ context.Context, event string, data map[string]any) {
	if !n.Enabled() {
		return
	}
	copied := make(map[string]any, len(data))
	for k, v := range data {
		copied[k] = v
	}
	payload, err := json.Marshal(Event{
		Event: event,
		Time:  time.Now().UTC().Format(time.RFC3339),
		Data:  copied,
	})
	if err != nil {
		logbuf.Warnf("notify", "encode webhook %s failed: %v", event, err)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.url, bytes.NewReader(payload))
		if err != nil {
			logbuf.Warnf("notify", "build webhook %s failed: %v", event, err)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Flagstone-Notifier")
		resp, err := n.client.Do(req)
		if err != nil {
			logbuf.Warnf("notify", "webhook %s failed: %v", event, err)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			logbuf.Warnf("notify", "webhook %s returned HTTP %d", event, resp.StatusCode)
		}
	}()
}
