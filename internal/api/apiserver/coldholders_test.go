package apiserver_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// The badge names the holder only for libraries the account may read.
func TestListColdHolders_NamesOnlyTheLibrariesTheCallerReads(t *testing.T) {
	here := newInstance(t, "here")
	for id, name := range map[string]string{"one": "Mirror", "two": "Archive"} {
		peer, err := here.cache.SavePeer(t.Context(), here.clock, settings.NewPeer{InstanceID: id, Name: name, Key: secrets.Secret("k"), State: "active"})
		if err != nil {
			t.Fatal(err)
		}
		for _, category := range []int64{here.music.ID, here.adult.ID} {
			link := settings.PeerLibrary{PeerID: peer.ID, CategoryID: category, PeerCategoryID: category, Direction: "pull", Files: "none", Acquire: "either", Cold: id == "two"}
			if err := here.cache.SetPeerLibrary(t.Context(), link); err != nil {
				t.Fatal(err)
			}
		}
	}
	for username, want := range map[string]int{"housemate": 1, "avs": 2} {
		response := here.as(t, username, http.MethodGet, "/api/v1/cold/holders", "")
		var got []struct {
			CategoryID int64  `json:"category_id"`
			Name       string `json:"name"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
			t.Fatal(response.Code, err)
		}
		if len(got) != want {
			t.Fatalf("%s sees %+v, want %d", username, got, want)
		}
		for _, holder := range got {
			if holder.Name != "Archive" || username == "housemate" && holder.CategoryID != here.music.ID {
				t.Errorf("%s: %+v, want the cold link's name", username, holder)
			}
		}
	}
}
