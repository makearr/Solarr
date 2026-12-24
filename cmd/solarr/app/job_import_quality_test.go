package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/service/webhook"
)

// opusTool measures one file as Opus and can read no other.
type opusTool struct{ mediatool.Tool }

func (opusTool) ReadTags(_ context.Context, paths []string) ([]mediatool.Probe, error) {
	if paths[0] != "/in/one.opus" {
		return []mediatool.Probe{{Err: mediatool.ErrToolMissing}}, nil
	}
	return []mediatool.Probe{{Measured: mediatool.Measured{AudioCodec: "opus", FormatName: "ogg", OverallBitrate: 128_000}}}, nil
}

func TestImportQuality_ProbeFactsThenTheGrabAndBothReachTheRules(t *testing.T) {
	server := newGoldenServerUsing(t, opusTool{Tool: mediatool.New(nil, 0)})
	libraries := server.seedLibraries(t)
	ctx := t.Context()
	p := server.process
	var item int64
	if err := p.library.Read().QueryRowContext(ctx, "SELECT id FROM desired_item WHERE work_id = ?", libraries.album).Scan(&item); err != nil {
		t.Fatal(err)
	}
	acquisition, err := library.NewAcquisitions(p.library).Create(ctx, library.NewAcquisition{
		DesiredItemID: &item, CandidateTitle: "Amber Lanterns-Quiet Orchards-2019-FLAC-GRP", DownloaderID: 1, DownloadClientRef: "nzo",
		Protocol: "usenet", State: "QUEUED", CreatedAt: 1, UpdatedAt: 1, QualityProfileID: model.QualityProfileNone,
	})
	if err != nil {
		t.Fatal(err)
	}
	measured := p.importQuality(ctx, acquisition.ID, libraries.music, "/in/one.opus")
	profile, found := p.cache.Snapshot().QualityProfile(measured)
	if !found {
		t.Fatalf("a measured Opus file fits %d, want a profile", measured)
	}
	if got := p.importQuality(ctx, acquisition.ID, libraries.music, "/in/booklet.pdf"); got != model.QualityProfileNone {
		t.Errorf("an unmeasured file = %d, want the grab's judgement", got)
	}

	send := func(method, target, body string, want int) []byte {
		t.Helper()
		code, reply := server.send(t, method, target, body)
		if code != want {
			t.Fatalf("%s %s = %d %s, want %d", method, target, code, reply, want)
		}
		return []byte(reply)
	}
	send(http.MethodPost, "/webhooks", `{"name":"Chat","preset":"generic","address":"https://hooks.example.org/x","events":[]}`, 201)
	rule := func(event string) string {
		return fmt.Sprintf(`{"name":"%s","event":"%s","webhook_id":1,"quality_profile_id":%d}`, event, event, profile.ID)
	}
	send(http.MethodPost, "/rules", rule("work_added"), 400)
	send(http.MethodPost, "/rules", `{"name":"x","event":"imported","webhook_id":1,"quality_profile_id":9999}`, 400)
	send(http.MethodPost, "/rules", rule("imported"), 201)
	send(http.MethodPost, "/rules", rule("grabbed"), 201)

	p.recordWebhook(model.WithQualityProfile(ctx, measured), libraries.music, libraries.album, webhook.EventImported)
	p.recordWebhookDownload(ctx, webhook.EventGrabbed, acquisition, "", "")

	waiting, err := library.NewWebhookPending(p.library).Of(ctx, 1, 10)
	if err != nil || len(waiting) != 1 || waiting[0].Event != "imported" {
		t.Fatalf("deliveries = %+v, %v; want only the import, the grab fit no profile", waiting, err)
	}
	var payload string
	if err := p.library.Read().QueryRowContext(ctx, "SELECT payload FROM webhook_pending").Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var sent webhook.Payload
	if err := json.Unmarshal([]byte(payload), &sent); err != nil || sent.QualityProfile == nil || *sent.QualityProfile != (webhook.QualityProfile{ID: profile.ID, Name: profile.Name}) {
		t.Errorf("payload = %s, %v", payload, err)
	}
	var runs []struct {
		Outcome string `json:"outcome"`
	}
	if err := json.Unmarshal(send(http.MethodGet, "/rules/2/runs", "", 200), &runs); err != nil || len(runs) != 1 || runs[0].Outcome != "quality" {
		t.Errorf("grab runs = %+v, %v", runs, err)
	}
}
