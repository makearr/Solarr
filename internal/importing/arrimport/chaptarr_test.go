package arrimport

import (
	"reflect"
	"testing"
)

func TestReadarrBook_NamesComeBestFirstAndSkipUnknownSources(t *testing.T) {
	cases := []struct {
		book ReadarrBook
		want []BookName
	}{
		{ReadarrBook{ForeignBookID: "4100"}, []BookName{{"goodreads", "4100"}}},
		{ReadarrBook{ForeignBookID: "hc:7", HardcoverBookID: "hc:7", GoodreadsWorkID: "gr:9"}, []BookName{{"hardcover", "7"}, {"goodreads", "9"}}},
		{ReadarrBook{ForeignBookID: "gr:9", GoodreadsWorkID: "gr:9"}, []BookName{{"goodreads", "9"}}},
		{ReadarrBook{ForeignBookID: "az:B000"}, nil},
	}
	for _, one := range cases {
		if got := one.book.Names(); !reflect.DeepEqual(got, one.want) {
			t.Errorf("Names(%+v) = %+v, want %+v", one.book, got, one.want)
		}
	}
}

func TestReadarrBook_TakesTheFolderProfileAndMonitoringOfItsFormat(t *testing.T) {
	author := ReadarrAuthor{
		ID: 3, AuthorName: "Ada Invented", EbookRootFolderPath: "/e", EbookQualityProfileID: 1,
		AudiobookRootFolderPath: "/a", AudiobookQualityProfile: 2,
	}
	ebook := ReadarrBook{MediaType: "ebook", Monitored: true, AudiobookMonitored: true}.inFormat(author)
	audio := ReadarrBook{MediaType: "audiobook", Monitored: true, AudiobookMonitored: true}.inFormat(author)
	if ebook.Author.RootFolderPath != "/e" || ebook.Author.QualityProfileID != 1 || ebook.Monitored {
		t.Errorf("ebook = %+v", ebook)
	}
	if audio.Author.RootFolderPath != "/a" || audio.Author.QualityProfileID != 2 || !audio.Monitored || audio.Author.AuthorName != "Ada Invented" {
		t.Errorf("audiobook = %+v", audio)
	}
}
