package app

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/service/webhook"
)

func TestRules_SaveDryRunSendAndRemove(t *testing.T) {
	server := newGoldenServer(t)
	ctx := context.Background()
	send := func(method, target, body string, want int) []byte {
		t.Helper()
		code, reply := server.send(t, method, target, body)
		if code != want {
			t.Fatalf("%s %s = %d %s, want %d", method, target, code, reply, want)
		}
		return []byte(reply)
	}
	var hook struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(send(http.MethodPost, "/webhooks", `{"name":"Chat","preset":"generic","address":"https://hooks.example.org/x","events":[]}`, 201), &hook); err != nil {
		t.Fatal(err)
	}
	if hook.ID != 1 {
		t.Fatalf("webhook id = %d", hook.ID)
	}
	send(http.MethodPost, "/rules", `{"name":"x","event":"health_raised","webhook_id":1,"tag_id":1}`, 400)
	send(http.MethodPost, "/rules", `{"name":"x","event":"imported","webhook_id":1,"reason":"STALLED"}`, 400)
	send(http.MethodPost, "/rules", `{"name":"x","event":"imported","webhook_id":2}`, 400)
	send(http.MethodPost, "/rules", `{"name":"x","event":"test","webhook_id":1}`, 400)
	send(http.MethodPost, "/rules", `{"name":"Stalls","event":"download_failed","webhook_id":1,"reason":"STALLED"}`, 201)

	server.process.recordWebhookInstance(ctx, webhook.EventDownloadFailed, "STALLED", "made up")
	var runs []struct {
		Outcome string `json:"outcome"`
	}
	if err := json.Unmarshal(send(http.MethodGet, "/rules/1/runs", "", 200), &runs); err != nil || len(runs) != 1 || runs[0].Outcome != "sent" {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	waiting, err := library.NewWebhookPending(server.process.library).Of(ctx, 1, 10)
	if err != nil || len(waiting) != 1 || waiting[0].Event != "download_failed" {
		t.Fatalf("deliveries = %+v, %v", waiting, err)
	}
	if err := json.Unmarshal(send(http.MethodPost, "/rules/preview", `{"name":"","event":"download_failed","webhook_id":1,"reason":"CORRUPT"}`, 200), &runs); err != nil || len(runs) != 1 || runs[0].Outcome != "reason" {
		t.Fatalf("dry run = %+v, %v", runs, err)
	}

	send(http.MethodDelete, "/webhooks/1", "", 409)
	send(http.MethodPut, "/rules/9", `{"name":"x","event":"imported","webhook_id":1}`, 404)
	send(http.MethodDelete, "/rules/1", "", 204)
	if kept, err := library.NewRuleLog(server.process.library).Runs(ctx, 1); err != nil || len(kept) != 0 {
		t.Errorf("runs of a removed rule = %+v, %v", kept, err)
	}
	send(http.MethodDelete, "/webhooks/1", "", 204)
}
