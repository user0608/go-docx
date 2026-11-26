package docx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

type failingWriter struct{ err error }

func (w failingWriter) Write(p []byte) (int, error) { return 0, w.err }

func TestDocumentWriteReportsFlushError(t *testing.T) {
	doc := openTestDocument(t, "small", nil)
	want := errors.New("write failed")
	if err := doc.Write(failingWriter{want}); !errors.Is(err, want) {
		t.Fatalf("Write error = %v, want %v", err, want)
	}
}

func TestDocumentOpenCloseReleasesFiles(t *testing.T) {
	if _, err := os.ReadDir("/proc/self/fd"); err != nil {
		t.Skip("requires Linux descriptor inventory")
	}
	doc := openTestDocument(t, "text", nil)
	path := filepath.Join(t.TempDir(), "template.docx")
	if err := doc.WriteToFile(path); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		opened, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		opened.Close()
	}
	after, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	if len(after) > len(before) {
		t.Fatalf("file descriptors grew from %d to %d", len(before), len(after))
	}
}

func TestDocumentConcurrentOpenAndReplace(t *testing.T) {
	doc := openTestDocument(t, "{a} {b}", nil)
	var archive bytes.Buffer
	if err := doc.Write(&archive); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := OpenBytes(archive.Bytes())
			if err != nil {
				t.Error(err)
				return
			}
			if err := d.ReplaceAll(PlaceholderMap{"a": "one", "b": "two"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
}

func TestDocumentTextSegmentsAndEntities(t *testing.T) {
	tests := []struct {
		name, text, want string
		values           PlaceholderMap
	}{
		{"space across runs", `{first </w:t></w:r><w:r><w:t>name}`, "Alice", PlaceholderMap{"first name": "Alice"}},
		{"XML entity in key", `{a&amp;b}`, "value", PlaceholderMap{"a&b": "value"}},
		{"multiple text elements", `{a}</w:t><w:br/><w:t>{b}`, "one + two", PlaceholderMap{"a": "one + ", "b": "two"}},
		{"fragmented within run", `prefix {fi</w:t><w:t>rst} {b} suffix`, "prefix one two suffix", PlaceholderMap{"first": "one", "b": "two"}},
		{"entity across text elements", `{a&amp;</w:t><w:t>b}`, "value", PlaceholderMap{"a&b": "value"}},
		{"repeated within run", `{a}</w:t><w:t>{a}</w:t><w:t>{a}`, "XXX", PlaceholderMap{"a": "X"}},
		{"empty within run", `{a}</w:t><w:t>{a}tail`, "tail", PlaceholderMap{"a": ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := openTestDocument(t, tt.text, nil)
			if err := doc.ReplaceAll(tt.values); err != nil {
				t.Fatal(err)
			}
			var result struct {
				Body struct {
					Paragraph struct {
						Runs []struct {
							Text []string `xml:"t"`
						} `xml:"r"`
					} `xml:"p"`
				} `xml:"body"`
			}
			if err := xml.Unmarshal(doc.GetFile(DocumentXml), &result); err != nil {
				t.Fatal(err)
			}
			var got string
			for _, run := range result.Body.Paragraph.Runs {
				for _, text := range run.Text {
					got += text
				}
			}
			if got != tt.want {
				t.Fatalf("text = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTextRunsAreNotDuplicated(t *testing.T) {
	doc := openTestDocument(t, "{a}</w:t><w:t>{b}", nil)
	runs := DocumentRuns(doc.Runs()).WithText()
	if len(runs) != 2 || len(runs.WithText()) != 2 {
		t.Fatal("WithText should return each text element exactly once")
	}
	placeholders, err := ParsePlaceholders(runs, doc.GetFile(DocumentXml))
	if err != nil {
		t.Fatal(err)
	}
	if len(placeholders) != 2 {
		t.Fatalf("got %d placeholders, want 2", len(placeholders))
	}
}

func TestDocumentWriteReportsCorruptUntouchedEntry(t *testing.T) {
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	for _, entry := range []struct{ name, content string }{
		{DocumentXml, `<w:document xmlns:w="urn:test"><w:body/></w:document>`},
		{"custom/data.bin", "payload to corrupt"},
	} {
		f, err := w.CreateHeader(&zip.FileHeader{Name: entry.name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(entry.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data := archive.Bytes()
	index := bytes.Index(data, []byte("payload to corrupt"))
	if index < 0 {
		t.Fatal("entry not found")
	}
	data[index] = 'X'
	doc, err := OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := doc.Write(&output); !errors.Is(err, zip.ErrChecksum) {
		t.Fatalf("Write error = %v, want checksum error", err)
	}
}

func TestDocumentRejectsCorruptZipEntry(t *testing.T) {
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	f, err := w.CreateHeader(&zip.FileHeader{Name: DocumentXml, Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	text := []byte(`<w:document xmlns:w="urn:test"><w:body/></w:document>`)
	if _, err := f.Write(text); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data := archive.Bytes()
	index := bytes.Index(data, text)
	if index < 0 {
		t.Fatal("entry not found")
	}
	data[index+1] = 'x'
	if _, err := OpenBytes(data); err == nil {
		t.Fatal("expected checksum error")
	}
}

func TestRunParserRejectsMalformedXML(t *testing.T) {
	for i, input := range []string{`<w:document>`, `<w:document></bad>`, `<w:document><w:r><w:t>&bad;</w:t></w:r></w:document>`} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			if err := NewRunParser([]byte(input)).Execute(); err == nil {
				t.Fatal("expected XML error")
			}
		})
	}
}
