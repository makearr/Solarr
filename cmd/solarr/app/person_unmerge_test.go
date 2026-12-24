package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestPersonMerge_IsListedPreviewedAndUndoneOverTheAPI(t *testing.T) {
	server := newGoldenServer(t)
	people := library.NewPeople(server.process.library)
	person := func(id, name string) int64 {
		personID, err := people.ResolvePerson(t.Context(), goldenSeededAt, library.PersonLink{Provider: "alpha:person", ExternalID: id, Person: library.PersonIdentity{Name: name}})
		if err != nil {
			t.Fatal(err)
		}
		return personID
	}
	winner, loser := person("w", "Ada Vale"), person("l", "A. Vale")
	send := func(method, target, body string, want int) []byte {
		t.Helper()
		code, reply := server.send(t, method, target, body)
		if code != want {
			t.Fatalf("%s %s = %d %s, want %d", method, target, code, reply, want)
		}
		return []byte(reply)
	}
	send(http.MethodPost, fmt.Sprintf("/people/%d/merge", loser), fmt.Sprintf(`{"into_id":%d}`, winner), 204)
	var merges []struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Reason string `json:"reason"`
	}
	list := fmt.Sprintf("/people/%d/merges", winner)
	if err := json.Unmarshal(send(http.MethodGet, list, "", 200), &merges); err != nil || len(merges) != 1 || merges[0].Name != "A. Vale" || merges[0].Reason != "manual" {
		t.Fatalf("merges = %+v, %v", merges, err)
	}
	undo := fmt.Sprintf("%s/%d/undo", list, merges[0].ID)
	preview := send(http.MethodPost, undo+"?preview=true", "", 200)
	held := func() (n int) {
		if err := server.process.library.Read().QueryRowContext(t.Context(), "SELECT CAST(COUNT(*) AS INTEGER) FROM person WHERE id = ?", loser).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if held() != 0 {
		t.Fatal("the preview put the person back")
	}
	if done := send(http.MethodPost, undo, "", 200); string(done) != string(preview) {
		t.Errorf("undo = %s, preview %s", done, preview)
	}
	if held() != 1 {
		t.Fatal("the person is not back")
	}
	send(http.MethodPost, undo, "", 409)
	if got := send(http.MethodGet, list, "", 200); string(got) != "[]\n" {
		t.Errorf("still listed: %s", got)
	}
}

func TestPersonID_IsForgottenAndTakenBackOverTheAPI(t *testing.T) {
	server := newGoldenServer(t)
	people := library.NewPeople(server.process.library)
	person, err := people.ResolvePerson(t.Context(), goldenSeededAt, library.PersonLink{Provider: "alpha:person", ExternalID: "a1", Person: library.PersonIdentity{Name: "Ada Vale"}})
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/people/%d/ids", person)
	want := func(method, target, body string, status int, reply string) {
		t.Helper()
		code, got := server.send(t, method, target, body)
		if code != status || (reply != "" && got != reply+"\n") {
			t.Fatalf("%s %s = %d %s, want %d %s", method, target, code, got, status, reply)
		}
	}
	id := `{"provider":"alpha:person","external_id":"a1"}`
	held := `{"follows":0,"forgotten":[],"held":[{"external_id":"a1","provider":"alpha:person"}],"pictures":0,"works":0}`
	forgotten := `{"follows":0,"forgotten":[{"external_id":"a1","provider":"alpha:person"}],"held":[],"pictures":0,"works":0}`
	want(http.MethodPost, path+"/forget", id, 204, "")
	want(http.MethodGet, path, "", 200, "")
	want(http.MethodPost, path+"/forget", id, 404, "")
	code, got := server.send(t, http.MethodGet, path, "")
	var a, b any
	if code != 200 || json.Unmarshal([]byte(got), &a) != nil || json.Unmarshal([]byte(forgotten), &b) != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("after forgetting = %d %s", code, got)
	}
	want(http.MethodPost, path+"/restore", id, 204, "")
	code, got = server.send(t, http.MethodGet, path, "")
	if code != 200 || json.Unmarshal([]byte(got), &a) != nil || json.Unmarshal([]byte(held), &b) != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("after taking back = %d %s", code, got)
	}
}
