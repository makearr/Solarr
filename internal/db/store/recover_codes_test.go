package store

import (
	"errors"
	"testing"
)

type codedError int

func (e codedError) Error() string { return "sqlite" }
func (e codedError) Code() int     { return int(e) }

// Only SQLite's own verdict on the file is corruption; a disk or a lock that failed the check is not.
func TestCheckFailure_OnlyADamagedFileIsCorrupt(t *testing.T) {
	const corruptIndex, readFailed, busy, interrupted = 779, 266, 5, 9
	for code, want := range map[codedError]bool{
		sqliteCorrupt: true, corruptIndex: true, sqliteNotADB: true, readFailed: false, busy: false, interrupted: false,
	} {
		err := checkFailure("library", "PRAGMA quick_check", code)
		if errors.Is(err, ErrCorrupt) != want || !errors.Is(err, code) {
			t.Errorf("code %d: %v, corrupt should be %t", int(code), err, want)
		}
	}
}
