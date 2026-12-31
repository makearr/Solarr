package instancelink

// ComparedTitle is a title of a linked library and who has files of it.
type ComparedTitle struct {
	WorkID           int64
	Title, SortTitle string
	Year             int
	Here, There      bool
}

// Compared is one page of them.
type Compared struct {
	Titles []ComparedTitle
	More   bool
}
