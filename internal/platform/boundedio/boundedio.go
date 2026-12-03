// Package boundedio reads a stream up to a cap and fails past it, so a cap never turns into silent truncation.
package boundedio

import (
	"fmt"
	"io"
)

// TooLargeError says a stream held more bytes than the caller allows.
type TooLargeError struct{ Limit int64 }

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("boundedio: input exceeds %d bytes", e.Limit)
}

// ReadAll reads r completely, or fails with *TooLargeError when it holds more than limit bytes.
func ReadAll(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, &TooLargeError{Limit: limit}
	}
	return data, nil
}
