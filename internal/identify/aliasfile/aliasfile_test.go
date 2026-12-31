package aliasfile

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func collect(entries *[]Entry) func(Entry) { return func(e Entry) { *entries = append(*entries, e) } }

func TestReadJSONTakesGoodEntriesAndReportsTheRest(t *testing.T) {
	var got []Entry
	report, err := ReadJSON(strings.NewReader(`{"format":"solarr-aliases","version":1,"aliases":[
		{"type":"Movie","name":" Harbour Lights ","alias":"Hafenlichter","language":"de"},
		{"type":"movie","name":"Harbour Lights"},
		{"type":"tv","alias":"Lights"},
		{"type":"tv","entity":"part","name":"Harbour","alias":"Ebb"},
		{"type":"tv","entity":"label","name":"Harbour","alias":"Ebb"},
		{"name":"Harbour","alias":"Ebb"},
		{"type":"tv","name":"Harbour","alias":"Ebb","confidence":2},
		7,
		{"type":"tv","provider":"TVDB","id":"9","alias":"Tide","confidence":0.5}]}`), collect(&got))
	want := []Entry{
		{Type: "movie", Entity: "work", Name: "Harbour Lights", Alias: "Hafenlichter", Language: "de", Kind: "alias", Confidence: 1},
		{Type: "tv", Entity: "work", Provider: "tvdb", ID: "9", Alias: "Tide", Kind: "alias", Confidence: 0.5},
	}
	problems := []Problem{{2, ProblemNoAlias}, {3, ProblemNoName}, {4, ProblemNoPart}, {5, ProblemEntity}, {6, ProblemNoType}, {7, ProblemConfidence}, {8, ProblemRow}}
	if err != nil || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(report, Report{Entries: 2, Skipped: 7, Problems: problems}) {
		t.Fatalf("got %+v\nreport %+v\nerr %v", got, report, err)
	}
}

func TestReadJSONRefusesAnotherFormat(t *testing.T) {
	for _, body := range []string{`[]`, `{"aliases":[]}`, `{"format":"other","aliases":[]}`, `not json`} {
		if _, err := ReadJSON(strings.NewReader(body), func(Entry) {}); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: err = %v", body, err)
		}
	}
}

func TestWrittenListsReadBack(t *testing.T) {
	entries := []Entry{
		{Type: "tv", Entity: "part", Name: "Harbour, The", Part: "s01e02", Alias: `"Ebb"`, Language: "en", Kind: "alias", Confidence: 0.8},
		{Type: "music", Entity: "person", Provider: "musicbrainz", ID: "x1", Alias: "The Tide", Kind: "alias", Confidence: 1},
	}
	for format, read := range map[string]func(*bytes.Buffer, func(Entry)) (Report, error){
		"json": func(b *bytes.Buffer, take func(Entry)) (Report, error) { return ReadJSON(b, take) },
		"csv":  func(b *bytes.Buffer, take func(Entry)) (Report, error) { return ReadCSV(b, take) },
	} {
		var buffer bytes.Buffer
		w, err := NewWriter(&buffer, format)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if err := w.Write(entry); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		var got []Entry
		report, err := read(&buffer, collect(&got))
		if err != nil || report.Skipped != 0 || !reflect.DeepEqual(got, entries) {
			t.Errorf("%s: %+v %+v %v", format, got, report, err)
		}
	}
}

func TestReadCSVNumbersTheSkippedLines(t *testing.T) {
	var got []Entry
	report, err := ReadCSV(strings.NewReader("alias,type,name,confidence\nEbb,tv,Harbour,\n,tv,Harbour,\nFlow,tv,Harbour,x\n"), collect(&got))
	if err != nil || len(got) != 1 || !reflect.DeepEqual(report.Problems, []Problem{{3, ProblemNoAlias}, {4, ProblemConfidence}}) {
		t.Fatalf("%+v %+v %v", got, report, err)
	}
	if _, err := ReadCSV(strings.NewReader("name\nx\n"), func(Entry) {}); !errors.Is(err, ErrFormat) {
		t.Errorf("no alias column: %v", err)
	}
}

func TestReadAniDBKeepsTheHeldAnimeByIDOrMainTitle(t *testing.T) {
	var got []string
	_, err := ReadAniDB(strings.NewReader("# dump\n1|1|x-jat|Minato\n1|4|en|Harbour\n2|1|x-jat|Other\n2|2|en|Another\n3|1|x-jat|Ebb\n3|2|en|Tide\n"),
		func(id, main string) (string, bool) { return "tv", id == "1" || main == "Ebb" }, func(e Entry) { got = append(got, e.Name+"="+e.Alias) })
	want := []string{"Minato=Minato", "Minato=Harbour", "Ebb=Ebb", "Ebb=Tide"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %v", got, err)
	}
}

func TestReadIMDbAKAsKeepsHeldTitlesOnly(t *testing.T) {
	var got []Entry
	_, err := ReadIMDbAKAs(strings.NewReader("titleId\tordering\ttitle\tregion\tlanguage\ttypes\tattributes\tisOriginalTitle\n"+
		"tt1\t1\tHafenlichter\tDE\t\\N\t\\N\t\\N\t0\ntt2\t1\tOther\tDE\tde\t\\N\t\\N\t0\n"),
		func(id string) (string, bool) { return "movie", id == "tt1" }, collect(&got))
	want := []Entry{{Type: "movie", Entity: "work", Provider: "imdb", ID: "tt1", Alias: "Hafenlichter", Kind: "alias", Confidence: 1}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v %v", got, err)
	}
}
