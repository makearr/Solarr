package spokenword_test

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/identify/spokenword"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		name    string
		signals spokenword.Signals
		want    spokenword.Verdict
	}{
		{"an album of songs", spokenword.Signals{SecondaryTypes: []string{"Live"}, Genres: []string{"rock", "pop"}}, spokenword.Verdict{}},
		{"songs minutes long", spokenword.Signals{MeanTrackLength: 9 * time.Minute}, spokenword.Verdict{}},
		{"files hours long", spokenword.Signals{MeanTrackLength: 61 * time.Minute}, spokenword.Verdict{Spoken: true}},
		{"songs for children are music", spokenword.Signals{Genres: []string{"Kids", "Children's Music"}}, spokenword.Verdict{}},
		{"audiobook secondary type", spokenword.Signals{SecondaryTypes: []string{"Audiobook"}}, spokenword.Verdict{Spoken: true}},
		{"audio drama secondary type", spokenword.Signals{SecondaryTypes: []string{"Audio drama"}}, spokenword.Verdict{Spoken: true}},
		{"spokenword secondary type", spokenword.Signals{SecondaryTypes: []string{"Compilation", "Spokenword"}}, spokenword.Verdict{Spoken: true}},
		{"a source genre", spokenword.Signals{Genres: []string{"Hörspiel"}}, spokenword.Verdict{Spoken: true}},
		{"an artist known for audio plays", spokenword.Signals{Genres: []string{"pop"}, ArtistGenres: []string{"audio play"}}, spokenword.Verdict{Spoken: true}},
		{"a children's audio drama by genre", spokenword.Signals{Genres: []string{"Kinder", "Hörspiel"}}, spokenword.Verdict{Spoken: true, ForChildren: true}},
		{"a children's audio drama by its artist", spokenword.Signals{SecondaryTypes: []string{"Audio drama"}, ArtistGenres: []string{"kids"}}, spokenword.Verdict{Spoken: true, ForChildren: true}},
		{"a numbered episode title", spokenword.Signals{Genres: []string{"pop"}, Title: "Folge 12: Das Gespensterschloss"}, spokenword.Verdict{Spoken: true}},
		{"a title that merely holds a number", spokenword.Signals{Title: "Greatest Hits 2"}, spokenword.Verdict{}},
		{"an artist with many numbered albums", spokenword.Signals{SiblingTitles: []string{"Folge 1", "Folge 2", "Episode 3", "Best of"}}, spokenword.Verdict{Spoken: true}},
		{"an artist with two numbered albums", spokenword.Signals{SiblingTitles: []string{"Folge 1", "Folge 2", "Best of"}}, spokenword.Verdict{}},
		{"nothing known", spokenword.Signals{}, spokenword.Verdict{}},
	}
	for _, c := range cases {
		if got := spokenword.Classify(c.signals); got != c.want {
			t.Errorf("%s: Classify = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestNumberedEpisode(t *testing.T) {
	for title, want := range map[string]string{"Folge 012: Das Schloss": "12", "Episode 7": "7", "Teil 0": "0", "Épisode 4": "4", "Le conte, épisode 5": "5", "Unepisode 6": "", "Greatest Hits 2": ""} {
		got, ok := spokenword.NumberedEpisode(title)
		if got != want || ok != (want != "") {
			t.Errorf("NumberedEpisode(%q) = %q, %v; want %q", title, got, ok, want)
		}
	}
}
