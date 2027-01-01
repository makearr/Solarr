package music

import "github.com/makearr/Solarr/internal/media"

// node is a genre with its sub-genres, also known by Wikidata's "<genre> music"; the rest of MusicBrainz's genres find
// their place by the genre their name ends with ("alternative rock" under Rock).
func node(name string, children ...media.GenreTreeTag) media.GenreTreeTag {
	return media.GenreTreeTag{Name: name, Aliases: []string{name + " music"}, Children: children}
}

// GenreTree is the music genres MusicBrainz's and Wikidata's are mapped onto (plan 10-libraries L1).
var GenreTree = media.GenreTree{
	Key: "music", Label: "Music", Version: 4,
	Tags: []media.GenreTreeTag{
		node("Rock",
			node("Metal", media.GenreTreeTag{Name: "Heavy Metal"}),
			media.GenreTreeTag{Name: "Punk", Aliases: []string{"Punk music", "punk rock"}, Children: []media.GenreTreeTag{{Name: "Post-Punk", Aliases: []string{"postpunk"}}}},
			node("Grunge"), node("New Wave"), media.GenreTreeTag{Name: "Rock and Roll", Aliases: []string{"Rock and Roll music", "rock & roll", "rock n roll"}, Children: []media.GenreTreeTag{node("Rockabilly")}}, node("AOR"),
			node("Psychedelic", node("Neo-Psychedelia")), node("Glam"), node("Post-Hardcore"), node("Surf")),
		node("Pop", media.GenreTreeTag{Name: "Synth-Pop", Aliases: []string{"Synth-Pop music", "synthpop"}}, node("Electropop"), node("Europop"), node("Schlager"), node("Ballad"), node("Britpop")),
		node("Electronic",
			node("House"), node("Techno"), node("Trance"), media.GenreTreeTag{Name: "Drum and Bass", Aliases: []string{"drum n bass", "dnb", "d&b", "d and b", "drum & bass", "drumnbass"}},
			node("Ambient"), media.GenreTreeTag{Name: "Downtempo", Aliases: []string{"Downtempo music", "downbeat", "down-beat"}}, media.GenreTreeTag{Name: "Trip Hop", Aliases: []string{"Trip Hop music", "triphop"}}, node("Electro"), node("Electronica"), node("Breakbeat"),
			node("Dubstep"), node("Industrial"), node("Big Beat"), node("Breaks"), node("Indietronica"), node("Happy Hardcore"),
			node("Rave"), node("UK Garage"), media.GenreTreeTag{Name: "EDM", Aliases: []string{"edm", "electronic dance music"}},
			node("Dance", node("Disco"), node("Eurodance"), node("Hi-NRG"), node("Club"))),
		{Name: "Hip Hop", Aliases: []string{"hip-hop", "hiphop", "rap", "hip hop music"}, Children: []media.GenreTreeTag{node("Trap"), node("Boom Bap")}},
		{Name: "R&B", Aliases: []string{"rnb", "r n b", "rhythm and blues", "rhythm & blues"}, Children: []media.GenreTreeTag{
			node("Soul"), node("Funk"), node("New Jack Swing"), node("Gospel"),
		}},
		node("Jazz", node("Swing"), node("Bebop"), node("Hard Bop"), node("Post-Bop"), media.GenreTreeTag{Name: "Fusion", Aliases: []string{"jazz fusion"}},
			node("Big Band")),
		node("Blues"),
		node("Country", node("Americana"), node("Bluegrass"), node("Country Pop"), node("Country Rock")),
		node("Folk", node("Singer-Songwriter"), node("Celtic")),
		node("Classical", node("Baroque"), node("Opera"), node("Romantic"), node("Contemporary Classical"), node("Classical Crossover")),
		node("Reggae", node("Dub"), node("Ska"), node("Dancehall")),
		node("Latin", node("Salsa"), node("Reggaeton"), node("Bossa Nova"), node("Latin Pop")),
		{Name: "Soundtrack", Aliases: []string{"film score", "score"}},
		node("World"), node("Experimental"), node("New Age"), node("Easy Listening"),
		{Name: "Christmas Music", Aliases: []string{"christmas"}},
		node("Comedy"), node("Spoken Word"), node("Children's Music"),
	},
}
