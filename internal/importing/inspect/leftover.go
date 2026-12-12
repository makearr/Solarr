package inspect

// The reasons a folder with no audio or video is reported, so a person sees why nothing was matched instead of nothing at all.
const (
	LeftoverEmpty    = "empty folder: nothing in it"
	LeftoverPictures = "pictures only (an image set): no audio or video to import"
	// The book library's twins name the ebook too, since a book library imports those.
	LeftoverPicturesBooks   = "pictures only (an image set): no ebook, audio or video to import"
	LeftoverIncompleteBooks = "no ebook, audio or video in it: only repair, index, release-info or other files (an unfinished download)"
	LeftoverDocuments       = "only text or Word documents (.txt, .html, .rtf, .docx): no audio or video to import"
	LeftoverDocumentsBooks  = "only plain-text or Word files (.txt, .html, .rtf, .docx): these are not taken as books"
	LeftoverTooSmall        = "only samples or stubs: every media file is below the size floor or in a sample folder"
	LeftoverIncomplete      = "no audio or video in it: only repair, index, release-info or other files (an unfinished download)"
)

// LeftoverReason says why a folder holding these files and no media is not an import; ok is false for a tree with archives, which unpack to find out.
// books names what a book library looks for, as the walk counts it.
func LeftoverReason(files []File, books bool) (reason string, ok bool) {
	if len(files) == 0 {
		return LeftoverEmpty, true
	}
	pictures, documents, junk := 0, 0, 0
	for _, file := range files {
		switch file.Class {
		case ClassArchive:
			return "", false
		case ClassArtwork:
			pictures++
		case ClassJunk:
			junk++
		case ClassDocument:
			documents++
		}
	}
	switch {
	case junk > 0:
		return LeftoverTooSmall, true
	case pictures > 0 && pictures >= len(files)/2:
		if books {
			return LeftoverPicturesBooks, true
		}
		return LeftoverPictures, true
	case documents > 0 && documents >= len(files)/2:
		if books {
			return LeftoverDocumentsBooks, true
		}
		return LeftoverDocuments, true
	}
	if books {
		return LeftoverIncompleteBooks, true
	}
	return LeftoverIncomplete, true
}
