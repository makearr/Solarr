package indexer

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"unicode/utf8"

	"golang.org/x/net/html/charset"
)

// DecodeXML reads an indexer's XML as leniently as it is written: any declared character set, HTML's named entities, and
// control characters XML forbids, one of which in one title would cost every other release of the answer.
func DecodeXML(body []byte, into any) error {
	err := decodeLenient(body, into)
	if err == nil {
		return nil
	}
	if cleaned := bytes.Map(xmlRune, body); !bytes.Equal(cleaned, body) && decodeLenient(cleaned, into) == nil {
		return nil
	}
	return err
}

func decodeLenient(body []byte, into any) error {
	decoder := xml.NewDecoder(bytes.NewReader(body))
	decoder.Strict = false
	decoder.Entity = xml.HTMLEntity
	decoder.CharsetReader = charset.NewReaderLabel
	return decoder.Decode(into)
}

// xmlRune drops what XML 1.0 forbids; a byte that is no UTF-8 becomes the replacement character.
func xmlRune(r rune) rune {
	switch {
	case r == '\t', r == '\n', r == '\r', r >= 0x20 && r != 0xFFFE && r != 0xFFFF && r <= utf8.MaxRune:
		return r
	}
	return -1
}

// answerError is the reason a Newznab error answer gives, or the parse error when the answer is none.
func answerError(body []byte, parse error) error {
	var refused struct {
		XMLName     xml.Name `xml:"error"`
		Code        string   `xml:"code,attr"`
		Description string   `xml:"description,attr"`
	}
	if answerCode(body) == 0 || decodeLenient(body, &refused) != nil {
		return parse
	}
	return fmt.Errorf("the indexer answered error %s: %s", refused.Code, refused.Description)
}
