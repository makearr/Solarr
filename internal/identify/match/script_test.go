package match

import "testing"

// Invented names, one row per spelling rule.
func TestCompare_WritingSystems(t *testing.T) {
	for _, test := range []struct {
		name  string
		a, b  string
		known bool
		max   float64
	}{
		{"fullwidth Latin", "Ｖａｋｏｒ　Ｍｅｌ", "Vakor Mel", true, 0},
		{"halfwidth katakana", "ﾊﾅﾐ", "ハナミ", true, 0},
		{"spaced letters", "V A K O R", "Vakor", true, 0},
		{"spaced kana", "モ　ミ　ア　ゲ", "モミアゲ", true, 0},
		{"traditional Chinese", "愛與夢", "爱与梦", true, 0},
		{"a Cyrillic letter for R", "VakoЯ", "Vakor", true, 0},
		{"kana to Latin", "ひかりのまち", "Hikari no Machi", true, 0},
		{"katakana with a double and a glide", "シャッター", "Shatta", true, 0},
		{"a glide", "きょうと", "Kyouto", true, 0},
		{"kanji has no reading", "光の街", "Hikari no Machi", false, 1},
		{"hangul has no reading", "빛의 거리", "Street of Light", false, 1},
		{"Cyrillic is not guessed", "Вакор", "Vakor", false, 1},
		{"two Cyrillic titles compare", "Вакор", "Вакор Мел", true, 0.6},
		{"two Latin titles compare", "Vakor", "Nebo", true, 1},
		{"digits alone are not Latin letters", "光の街 2", "2", true, 1},
	} {
		penalty, known := Compare(test.a, test.b)
		if known != test.known || penalty > test.max {
			t.Errorf("%s: Compare(%q, %q) = %v, %t, want at most %v, %t", test.name, test.a, test.b, penalty, known, test.max, test.known)
		}
	}
}

// A title in another writing system is left out of the distance, not counted against it.
func TestCompute_AnotherWritingSystemIsNoEvidence(t *testing.T) {
	claimed := Claimed{Identity{Title: "Hikari", Year: 2001}}
	got := Compute(claimed, Candidate{Identity: Identity{Title: "光の街", Year: 2001}}, nil)

	if len(got.Parts) != 1 || got.Parts[0].Dimension != DimensionYear || got.Total != 0 {
		t.Errorf("Compute = %+v, want the year alone", got)
	}
}

// Word by word, a title spaced out letter by letter is one word.
func TestCompare_SpacedLettersAreOneWord(t *testing.T) {
	for _, pair := range [][2]string{{"V A K O R", "Vakor"}, {"モ　ミ　ア　ゲ", "モミアゲ"}} {
		if got := TitleSimilarity(pair[0], pair[1]); got != 1 {
			t.Errorf("TitleSimilarity(%q, %q) = %v, want 1", pair[0], pair[1], got)
		}
	}
}
