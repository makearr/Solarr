// Package bookmeta reads what a book says of itself: the title, author and ids in a Calibre metadata.opf beside it or
// in an EPUB's own package file.
package bookmeta

import (
	"archive/zip"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/xmltext"
)

// Limits on what is read from an untrusted file.
const (
	maxContainerBytes = 64 << 10
	maxPackageBytes   = 1 << 20
	maxZipEntries     = 5000
)

// Meta is what the file says; every field may be empty.
type Meta struct {
	Title       string
	Authors     []string
	ISBN        string
	ASIN        string
	Language    string
	Series      string
	SeriesIndex float64
}

// Read answers the metadata of the book at absPath: a metadata.opf in its folder first, else, for an EPUB, the
// package file inside it. ok is false when neither names anything.
func Read(fsys fsx.FS, absPath string) (Meta, bool) {
	if meta, ok := readSidecar(fsys, path.Join(path.Dir(absPath), "metadata.opf")); ok {
		return meta, true
	}
	if strings.EqualFold(path.Ext(absPath), ".epub") {
		return readEPUB(fsys, absPath)
	}
	return Meta{}, false
}

// FromTags is what an audiobook file's tags say of the book: the album is its title, the album artist (else the artist)
// its author, and the ISBN or ASIN tags that Audible rips and most taggers write its ids. tag answers the first present
// value of the names asked, as mediatool.Tags.First does.
func FromTags(tag func(names ...string) string) (Meta, bool) {
	meta := Meta{
		Title: tag("album"), ISBN: isbnOf(tag("isbn")), ASIN: strings.ToUpper(strings.TrimSpace(tag("asin", "audible_asin"))),
	}
	if author := tag("albumartist", "artist"); author != "" {
		meta.Authors = []string{author}
	}
	return meta, meta.Title != "" || len(meta.Authors) > 0 || meta.ISBN != "" || meta.ASIN != ""
}

func readSidecar(fsys fsx.FS, opfPath string) (Meta, bool) {
	file, err := fsys.Open(opfPath)
	if err != nil {
		return Meta{}, false
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxPackageBytes))
	if err != nil {
		return Meta{}, false
	}
	return parsePackage(data)
}

func readEPUB(fsys fsx.FS, epubPath string) (Meta, bool) {
	info, err := fsys.Stat(epubPath)
	if err != nil {
		return Meta{}, false
	}
	file, err := fsys.Open(epubPath)
	if err != nil {
		return Meta{}, false
	}
	defer func() { _ = file.Close() }()
	archive, err := zip.NewReader(file, info.Size)
	if err != nil || len(archive.File) > maxZipEntries {
		return Meta{}, false
	}
	container, ok := readEntry(archive, "META-INF/container.xml", maxContainerBytes)
	if !ok {
		return Meta{}, false
	}
	var parsed struct {
		Rootfiles []struct {
			FullPath string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if xmltext.NewDecoder(container).Decode(&parsed) != nil || len(parsed.Rootfiles) == 0 {
		return Meta{}, false
	}
	root := parsed.Rootfiles[0].FullPath
	if root == "" || strings.HasPrefix(root, "/") || strings.Contains(root, "..") {
		return Meta{}, false
	}
	pkg, ok := readEntry(archive, root, maxPackageBytes)
	if !ok {
		return Meta{}, false
	}
	return parsePackage(pkg)
}

// readEntry reads at most limit bytes of the named entry.
func readEntry(archive *zip.Reader, name string, limit int64) ([]byte, bool) {
	for _, entry := range archive.File {
		if entry.Name != name {
			continue
		}
		reader, err := entry.Open()
		if err != nil {
			return nil, false
		}
		defer func() { _ = reader.Close() }()
		data, err := io.ReadAll(io.LimitReader(reader, limit))
		return data, err == nil
	}
	return nil, false
}

type opfPackage struct {
	Metadata struct {
		Titles   []string `xml:"title"`
		Creators []struct {
			ID   string `xml:"id,attr"`
			Role string `xml:"role,attr"`
			Name string `xml:",chardata"`
		} `xml:"creator"`
		Languages   []string `xml:"language"`
		Identifiers []struct {
			Scheme string `xml:"scheme,attr"`
			Value  string `xml:",chardata"`
		} `xml:"identifier"`
		Metas []struct {
			Name    string `xml:"name,attr"`
			Content string `xml:"content,attr"`
			// Refines, Property and Value are EPUB 3's way to say it of another element.
			Refines  string `xml:"refines,attr"`
			Property string `xml:"property,attr"`
			Value    string `xml:",chardata"`
		} `xml:"meta"`
	} `xml:"metadata"`
}

// authors are the creators credited as authors, or all of them when none is: an anthology names only its editor.
func (pkg opfPackage) authors() []string {
	roleOf := map[string]string{}
	for _, one := range pkg.Metadata.Metas {
		if one.Property == "role" {
			roleOf[strings.TrimPrefix(one.Refines, "#")] = one.Value
		}
	}
	var credited, all []string
	for _, creator := range pkg.Metadata.Creators {
		name := strings.TrimSpace(creator.Name)
		if name == "" {
			continue
		}
		all = append(all, name)
		role := creator.Role
		if role == "" && creator.ID != "" {
			role = roleOf[creator.ID]
		}
		if role = strings.ToLower(strings.TrimSpace(role)); role == "" || role == "aut" {
			credited = append(credited, name)
		}
	}
	if len(credited) > 0 {
		return credited
	}
	return all
}

func parsePackage(data []byte) (Meta, bool) {
	var pkg opfPackage
	if xmltext.NewDecoder(data).Decode(&pkg) != nil {
		return Meta{}, false
	}
	meta := Meta{Authors: pkg.authors()}
	if len(pkg.Metadata.Titles) > 0 {
		meta.Title = strings.TrimSpace(pkg.Metadata.Titles[0])
	}
	if len(pkg.Metadata.Languages) > 0 {
		meta.Language = strings.TrimSpace(pkg.Metadata.Languages[0])
	}
	for _, identifier := range pkg.Metadata.Identifiers {
		value := strings.TrimSpace(identifier.Value)
		switch strings.ToUpper(identifier.Scheme) {
		case "ASIN", "MOBI-ASIN", "AMAZON":
			if meta.ASIN == "" {
				meta.ASIN = value
			}
		default:
			if isbn := isbnOf(value); isbn != "" && meta.ISBN == "" {
				meta.ISBN = isbn
			}
		}
	}
	for _, one := range pkg.Metadata.Metas {
		switch one.Name {
		case "calibre:series":
			meta.Series = strings.TrimSpace(one.Content)
		case "calibre:series_index":
			meta.SeriesIndex, _ = strconv.ParseFloat(strings.TrimSpace(one.Content), 64)
		}
	}
	return meta, meta.Title != "" || len(meta.Authors) > 0 || meta.ISBN != "" || meta.ASIN != ""
}

// isbnOf is the identifier as a bare ISBN-13 or a valid ISBN-10, empty when it is neither.
func isbnOf(identifier string) string {
	value := strings.ToLower(identifier)
	value = strings.TrimPrefix(value, "urn:isbn:")
	value = strings.NewReplacer("-", "", " ", "").Replace(strings.ToUpper(value))
	switch len(value) {
	case 13:
		if (strings.HasPrefix(value, "978") || strings.HasPrefix(value, "979")) && allDigits(value) {
			return value
		}
	case 10:
		if validISBN10(value) {
			return value
		}
	}
	return ""
}

func allDigits(value string) bool {
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return value != ""
}

func validISBN10(value string) bool {
	sum := 0
	for index, r := range value {
		var digit int
		switch {
		case r >= '0' && r <= '9':
			digit = int(r - '0')
		case r == 'X' && index == 9:
			digit = 10
		default:
			return false
		}
		sum += digit * (10 - index)
	}
	return sum%11 == 0
}
