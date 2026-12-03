package boundedio

import (
	"errors"
	"strings"
	"testing"
)

func TestReadAll_AtTheLimitSucceedsOneOverFails(t *testing.T) {
	data, err := ReadAll(strings.NewReader("abcd"), 4)
	if err != nil || string(data) != "abcd" {
		t.Fatalf("at the limit: %q, %v", data, err)
	}
	_, err = ReadAll(strings.NewReader("abcde"), 4)
	var tooLarge *TooLargeError
	if !errors.As(err, &tooLarge) || tooLarge.Limit != 4 {
		t.Fatalf("one over: err = %v, want *TooLargeError{4}", err)
	}
}
