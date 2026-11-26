package docx

import (
	"archive/zip"
	"bytes"
	"testing"
)

func openTestDocument(t *testing.T, text string, media []byte) *Document {
	t.Helper()
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	files := map[string][]byte{
		DocumentXml: []byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`),
	}
	if media != nil {
		files["word/media/image1.jpg"] = media
	}
	for name, data := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	doc, err := OpenBytes(archive.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestDocumentSequentialReplace(t *testing.T) {
	doc := openTestDocument(t, "{a} {b}", nil)
	for _, pair := range [][2]string{{"a", "uno"}, {"b", "dos"}, {"missing", "ignored"}} {
		if err := doc.Replace(pair[0], pair[1]); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Contains(doc.GetFile(DocumentXml), []byte("uno dos")) {
		t.Fatal("unexpected replacement output")
	}
}

func TestDocumentPreservesReplacedMedia(t *testing.T) {
	doc := openTestDocument(t, "{a}", []byte("original image"))
	// A media payload containing placeholder-like text must not be parsed or counted.
	want := []byte("new image {a}")
	if err := doc.SetFile("word/media/image1.jpg", want); err != nil {
		t.Fatal(err)
	}
	if err := doc.ReplaceAll(PlaceholderMap{"a": "uno"}); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := doc.Write(&output); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenBytes(output.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.GetFile("word/media/image1.jpg"); !bytes.Equal(got, want) {
		t.Fatalf("media = %q, want %q", got, want)
	}
}

func TestDocumentUnicodeDelimitedKey(t *testing.T) {
	oldOpen, oldClose := OpenDelimiter, CloseDelimiter
	t.Cleanup(func() { ChangeOpenCloseDelimiter(oldOpen, oldClose) })
	ChangeOpenCloseDelimiter('«', '»')
	doc := openTestDocument(t, "Ñ «ruc»", nil)
	if err := doc.ReplaceAll(PlaceholderMap{"«ruc»": "123"}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(doc.GetFile(DocumentXml), []byte("Ñ 123")) {
		t.Fatal("unexpected replacement output")
	}
}

func BenchmarkDocument_ReplaceAll(b *testing.B) {
	for n := 0; n < b.N; n++ {
		replaceMap := PlaceholderMap{
			"key":                         "REPLACE some more",
			"key-with-dash":               "REPLACE",
			"key-with-dashes":             "REPLACE",
			"key with space":              "REPLACE",
			"key_with_underscore":         "REPLACE",
			"multiline":                   "REPLACE",
			"key.with.dots":               "REPLACE",
			"mixed-key.separator_styles#": "REPLACE",
			"yet-another_placeholder":     "REPLACE",
			"foo":                         "bar",
		}

		doc, err := Open("./examples/simple/template.docx")
		if err != nil {
			panic(err)
		}

		err = doc.ReplaceAll(replaceMap)
		if err != nil {
			panic(err)
		}

		err = doc.WriteToFile("/tmp/replaced.docx")
		if err != nil {
			panic(err)
		}
	}
}
