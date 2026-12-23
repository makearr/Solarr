package aria2_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/aria2"
	"github.com/makearr/Solarr/internal/acquiring/clienttest"
	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// rpc answers each method with its result, refusing a call whose first parameter is not the secret.
func rpc(results map[string]string) *clienttest.Server {
	server := &clienttest.Server{}
	server.Answer = func(request clienttest.Request) (clienttest.Route, bool) {
		var call struct {
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal([]byte(request.Body), &call)
		if len(call.Params) == 0 || string(call.Params[0]) != `"token:s3cret"` {
			return clienttest.Route{Body: `{"id":"solarr","jsonrpc":"2.0","error":{"code":1,"message":"Unauthorized"}}`}, true
		}
		result, found := results[call.Method]
		if !found {
			return clienttest.Route{Body: `{"id":"solarr","jsonrpc":"2.0","error":{"code":1,"message":"No such method"}}`}, true
		}
		return clienttest.Route{Body: `{"id":"solarr","jsonrpc":"2.0","result":` + result + `}`}, true
	}
	return server
}

func driver(t *testing.T, server *clienttest.Server, secret string) download.Driver {
	t.Helper()
	return download.NewTorrent(aria2.Downloader{Client: aria2.NewClient(httpClient(t, server), "http://aria2:6800", "", secret)})
}

func TestDownloader_AddSendsTheSecretFirstAndAnswersTheInfoHash(t *testing.T) {
	server := rpc(map[string]string{"aria2.addTorrent": `"2089b05ecca3d829"`})
	ref, err := driver(t, server, "s3cret").Add(t.Context(), download.AddRequest{File: clienttest.TorrentFile("a")})
	if err != nil || len(ref) != 40 || server.Seen[0].Path != "/rpc" {
		t.Fatalf("Add = %q, %v at %s", ref, err, server.Seen[0].Path)
	}
	if _, err := driver(t, server, "wrong").Add(t.Context(), download.AddRequest{File: clienttest.TorrentFile("a")}); !errors.Is(err, download.ErrRefused) {
		t.Errorf("a wrong secret: %v", err)
	}
}

func status(gid, state, hash, name, total, done string) string {
	return `{"gid":"` + gid + `","status":"` + state + `","infoHash":"` + hash + `","totalLength":"` + total +
		`","completedLength":"` + done + `","downloadSpeed":"5","dir":"/downloads","bittorrent":{"info":{"name":"` + name + `"}}}`
}

func TestDownloader_DownloadsJoinsEveryListByInfoHash(t *testing.T) {
	server := rpc(map[string]string{
		"aria2.tellActive":  `[` + status("1", "active", "AAAA", "Album", "10", "10") + `,` + status("2", "active", "bbbb", "Going", "10", "4") + `]`,
		"aria2.tellWaiting": `[` + status("3", "paused", "cccc", "Held", "10", "1") + `]`,
		"aria2.tellStopped": `[` + status("4", "complete", "dddd", "", "0", "0") + `,` + status("5", "active", "dddd", "Magnet", "10", "2") + `]`,
	})
	got, err := driver(t, server, "s3cret").Downloads(t.Context(), "")
	if err != nil {
		t.Fatalf("Downloads: %v", err)
	}
	var summary []string
	for _, one := range got {
		summary = append(summary, one.ClientRef+" "+one.Name+" "+string(one.State)+" "+one.Path)
	}
	want := []string{"aaaa Album completed /downloads/Album", "bbbb Going downloading ", "cccc Held paused ", "dddd Magnet downloading "}
	if !reflect.DeepEqual(summary, want) {
		t.Errorf("downloads = %q, want %q", summary, want)
	}
}

func TestDownloader_RemoveFindsTheGidByHash(t *testing.T) {
	server := rpc(map[string]string{
		"aria2.tellActive": `[` + status("7", "active", "aaaa", "Album", "10", "4") + `]`, "aria2.tellWaiting": `[]`, "aria2.tellStopped": `[]`,
		"aria2.forceRemove": `"7"`, "aria2.removeDownloadResult": `"OK"`,
	})
	if err := driver(t, server, "s3cret").Remove(t.Context(), "AAAA", true); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	last := server.Seen[len(server.Seen)-1].Body
	if !strings.Contains(last, "removeDownloadResult") || !strings.Contains(last, `"7"`) {
		t.Errorf("last call = %s", last)
	}
}

// httpClient is an httpx.Client over server, with limits no test reaches.
func httpClient(t *testing.T, server *clienttest.Server) *httpx.Client {
	t.Helper()
	fake := clock.NewFakeAtEpoch()
	limiter := httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter)
	breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute})
	return httpx.NewClient(fake, httpx.NewGuard(nil, nil, nil), limiter, breaker, httpx.ClientConfig{
		Provider: "download-client-test", UserAgent: "test", Transport: server,
	})
}

func TestDownloader_AMagnetsMetadataFetchIsNeverAFinishedDownload(t *testing.T) {
	metadata := status("1", "complete", "eeee", "", "0", "0")
	content := status("2", "active", "eeee", "Album", "10", "10")
	for name, tc := range map[string]struct {
		active, stopped string
		want            string
	}{
		"metadata alone":               {stopped: metadata, want: "eeee  downloading "},
		"metadata then content":        {active: content, stopped: metadata, want: "eeee Album completed /downloads/Album"},
		"content then metadata":        {active: metadata, stopped: content, want: "eeee Album completed /downloads/Album"},
		"removed by a person":          {stopped: status("3", "removed", "eeee", "Album", "10", "2"), want: "eeee Album removed "},
		"metadata that followed":       {stopped: strings.Replace(metadata, `"bittorrent"`, `"followedBy":["2"],"bittorrent"`, 1), want: "eeee  downloading "},
		"named metadata that followed": {stopped: strings.Replace(status("1", "complete", "eeee", "Album", "0", "0"), `"bittorrent"`, `"followedBy":["2"],"bittorrent"`, 1), want: "eeee Album downloading "},
	} {
		server := rpc(map[string]string{
			"aria2.tellActive": `[` + tc.active + `]`, "aria2.tellWaiting": `[]`, "aria2.tellStopped": `[` + tc.stopped + `]`,
		})
		got, err := driver(t, server, "s3cret").Downloads(t.Context(), "")
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: Downloads = %v, %v", name, got, err)
		}
		if line := got[0].ClientRef + " " + got[0].Name + " " + string(got[0].State) + " " + got[0].Path; line != tc.want {
			t.Errorf("%s: = %q, want %q", name, line, tc.want)
		}
	}
}

// A download aria2 stopped for its own disk is a local error; one stopped for the release is not (TRACK-10).
func TestDownloader_DiskErrorCodesAreLocalErrors(t *testing.T) {
	failed := func(gid, hash, code, message string) string {
		return strings.Replace(status(gid, "error", hash, "Album", "10", "4"), `"dir"`, `"errorCode":"`+code+`","errorMessage":"`+message+`","dir"`, 1)
	}
	server := rpc(map[string]string{
		"aria2.tellActive": `[]`, "aria2.tellWaiting": `[]`,
		"aria2.tellStopped": `[` + failed("1", "aaaa", "9", "not enough disk space") + `,` + failed("2", "bbbb", "3", "resource not found") + `]`,
	})
	got, err := driver(t, server, "s3cret").Downloads(t.Context(), "")
	if err != nil || len(got) != 2 {
		t.Fatalf("Downloads = %+v, %v", got, err)
	}
	if !got[0].LocalError || got[1].LocalError || got[0].State != download.StateFailed {
		t.Errorf("downloads = %+v, want the disk error local and the missing resource not", got)
	}
	if !strings.Contains(server.Seen[0].Body, `"errorCode"`) || !strings.Contains(server.Seen[0].Body, `"uploadLength"`) {
		t.Errorf("asked %s, want the error code and what was shared among the keys", server.Seen[0].Body)
	}
}

func TestDownloader_ReadsWhatATorrentHasShared(t *testing.T) {
	server := rpc(map[string]string{
		"aria2.tellActive":  `[` + strings.Replace(status("1", "active", "aaaa", "Album", "10", "10"), `"dir"`, `"uploadLength":"25","dir"`, 1) + `]`,
		"aria2.tellWaiting": `[]`, "aria2.tellStopped": `[]`,
	})
	got, err := driver(t, server, "s3cret").Downloads(t.Context(), "")
	if err != nil || len(got) != 1 || got[0].Ratio != 2.5 || !got[0].NoSeedingTime {
		t.Errorf("Downloads = %+v, %v; want a ratio of 2.5 and no seeding time", got, err)
	}
}

// Every pause lists what aria2 holds once, however many downloads it names, and leaves the others alone.
func TestDownloader_PauseListsOnceAndActsOnTheNamedOnly(t *testing.T) {
	server := rpc(map[string]string{
		"aria2.tellActive": `[` + status("1", "active", "aaaa", "A", "10", "4") + `,` + status("2", "active", "bbbb", "B", "10", "4") +
			`,` + status("3", "active", "cccc", "C", "10", "4") + `]`,
		"aria2.tellWaiting": `[]`, "aria2.tellStopped": `[]`, "aria2.forcePause": `"OK"`,
	})
	if err := driver(t, server, "s3cret").Pause(t.Context(), []string{"aaaa", "bbbb"}); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if len(server.Seen) != 5 {
		t.Errorf("%d requests, want three lists and two pauses", len(server.Seen))
	}
}
