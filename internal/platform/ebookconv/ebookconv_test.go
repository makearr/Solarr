package ebookconv_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/platform/boundedio"
	"github.com/makearr/Solarr/internal/platform/ebookconv"
)

type noTools struct{}

func (noTools) Run(context.Context, string, ...string) ([]byte, error) {
	return nil, errors.New("none")
}
func (noTools) Lookup(string) error { return errors.New("not found") }

func entries(t *testing.T, data []byte) map[string]string {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for i, file := range reader.File {
		opened, _ := file.Open()
		body, _ := io.ReadAll(opened)
		_ = opened.Close()
		if i == 0 && (file.Name != "mimetype" || file.Method != zip.Store) {
			t.Errorf("first entry = %q method %d, want mimetype stored", file.Name, file.Method)
		}
		out[file.Name] = string(body)
	}
	return out
}

func TestTextToEPUBMakesAReadableEpubWithEscapedParagraphs(t *testing.T) {
	var out bytes.Buffer
	if err := ebookconv.TextToEPUB("Zela & Moru", strings.NewReader("First <one>\n\nSecond"), &out); err != nil {
		t.Fatal(err)
	}
	got := entries(t, out.Bytes())
	if got["mimetype"] != "application/epub+zip" || !strings.Contains(got["OEBPS/chapter.xhtml"], "<p>First &lt;one&gt;</p>") || !strings.Contains(got["OEBPS/content.opf"], "Zela &amp; Moru") {
		t.Errorf("epub = %v", got)
	}
}

func TestTheSameTextMakesTheSameEpubAndAnotherTextAnotherIdentifier(t *testing.T) {
	convert := func(text string) []byte {
		var out bytes.Buffer
		if err := ebookconv.TextToEPUB("Lantern", strings.NewReader(text), &out); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	first := convert("abcd")
	if !bytes.Equal(first, convert("abcd")) {
		t.Error("two conversions of one text differ")
	}
	if entries(t, first)["OEBPS/content.opf"] == entries(t, convert("dcba"))["OEBPS/content.opf"] {
		t.Error("two texts of one length share an identifier")
	}
}

func TestPandocIsOptional(t *testing.T) {
	if err := ebookconv.ViaPandoc(t.Context(), noTools{}, "in.docx", "out.epub"); !errors.Is(err, ebookconv.ErrNeedsPandoc) {
		t.Errorf("without pandoc = %v, want ErrNeedsPandoc", err)
	}
	if _, viaPandoc := ebookconv.Formats(noTools{}); len(viaPandoc) != 0 {
		t.Errorf("pandoc formats without pandoc = %v", viaPandoc)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { return len(p), nil }

func TestMarkupOverTheCapFailsInsteadOfTruncating(t *testing.T) {
	const limit = 64 << 20
	var out bytes.Buffer
	for name, convert := range map[string]func(io.Reader) error{
		"text": func(r io.Reader) error { return ebookconv.TextToEPUB("t", r, &out) },
		"html": func(r io.Reader) error { return ebookconv.HTMLToEPUB("t", r, &out) },
	} {
		var tooLarge *boundedio.TooLargeError
		if err := convert(io.LimitReader(zeros{}, limit+1)); !errors.As(err, &tooLarge) {
			t.Errorf("%s one byte over the cap: err = %v, want *boundedio.TooLargeError", name, err)
		}
		if out.Len() != 0 {
			t.Errorf("%s wrote %d bytes of output before failing", name, out.Len())
		}
	}
}
