// Package natsort orders names as a person numbers them: "Part 2" before "Part 10".
package natsort

import (
	"cmp"
	"strconv"
	"strings"
)

// maxDigits is the longest run of digits an int64 holds whatever they are.
const maxDigits = 18

// Compare orders two names by their numbers and letters, case aside; names equal that way are ordered by their bytes.
func Compare(a, b string) int {
	restA, restB := a, b
	for restA != "" && restB != "" {
		digitsA, digitsB := leadingDigits(restA), leadingDigits(restB)
		if digitsA != "" && digitsB != "" {
			numberA, _ := strconv.ParseInt(digitsA, 10, 64)
			numberB, _ := strconv.ParseInt(digitsB, 10, 64)
			if numberA != numberB {
				return cmp.Compare(numberA, numberB)
			}
			restA, restB = restA[len(digitsA):], restB[len(digitsB):]
			continue
		}
		if order := cmp.Compare(lower(restA[0]), lower(restB[0])); order != 0 {
			return order
		}
		restA, restB = restA[1:], restB[1:]
	}
	return cmp.Or(cmp.Compare(len(restA), len(restB)), strings.Compare(a, b))
}

func lower(letter byte) byte {
	if letter >= 'A' && letter <= 'Z' {
		return letter + 'a' - 'A'
	}
	return letter
}

func leadingDigits(text string) string {
	end := 0
	for end < min(len(text), maxDigits) && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	return text[:end]
}
