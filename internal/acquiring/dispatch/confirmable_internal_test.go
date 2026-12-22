package dispatch

import "testing"

func TestOnlyAQuestionOfReadingsIsAPersonsToOverride(t *testing.T) {
	for rejections, want := range map[string]bool{
		`[{"Rule":"ambiguous_numbering"}]`:                    true,
		`[{"Rule":"ambiguous_numbering"},{"Rule":"upgrade"}]`: false,
		`[{"Rule":"upgrade"}]`:                                false, `[]`: false, ``: false,
	} {
		if got := confirmable(rejections); got != want {
			t.Errorf("confirmable(%s) = %v, want %v", rejections, got, want)
		}
	}
}
