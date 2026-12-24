// Package xmltext reads XML files as people's tools write them: in any charset, and with a declaration that is wrong.
package xmltext

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/unicode"
)

// NewDecoder decodes data by its byte order mark, else by the charset it declares. A file that declares UTF-16 without
// the mark is UTF-8 with a wrong label, as .NET tools write it; one with an unknown label is read as it is.
func NewDecoder(data []byte) *xml.Decoder {
	if bytes.HasPrefix(data, []byte("\xff\xfe")) || bytes.HasPrefix(data, []byte("\xfe\xff")) {
		if converted, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().Bytes(data); err == nil {
			data = converted
		}
	}
	decoder := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	decoder.CharsetReader = func(label string, input io.Reader) (io.Reader, error) {
		if strings.HasPrefix(strings.ToLower(label), "utf-16") {
			return input, nil
		}
		if converted, err := charset.NewReaderLabel(label, input); err == nil {
			return converted, nil
		}
		return input, nil
	}
	return decoder
}
