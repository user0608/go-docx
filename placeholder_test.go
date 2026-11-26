package docx

import (
	"encoding/xml"
	"strings"
	"testing"
)

var (
	textMapping = PlaceholderMap{
		"single":                  "Replaced text",
		"fragmented_placeholder":  "Replaced text",
		"yet-another-placeholder": "Replaced text",
		"some_placeholder":        "Replaced text",
		"foo_bar":                 "BAR BAZ",
	}
)

func TestParsePlaceholders(t *testing.T) {
	docBytes := readFile(t, "./test/placeholder.xml")
	expectedPlaceholderCount := 6

	parser := NewRunParser(docBytes)
	err := parser.Execute()
	if err != nil {
		t.Errorf("parser.Execute failed: %s", err)
	}

	placeholders, err := ParsePlaceholders(parser.Runs().WithText(), docBytes)
	if err != nil {
		t.Error(err)
		return
	}
	if len(placeholders) != expectedPlaceholderCount {
		t.Errorf("did not parse all placeholders, want=%d, have=%d", expectedPlaceholderCount, len(placeholders))
	}

	for key := range textMapping {
		expectedKey := AddPlaceholderDelimiter(key)

		valid := false
		for _, placeholder := range placeholders {
			if expectedKey == placeholder.Text(docBytes) {
				valid = true
				continue
			}
		}
		if !valid {
			t.Errorf("did not find expected placeholder %s", expectedKey)
		}
	}
}

func TestUnicodePlaceholderReplacement(t *testing.T) {
	tests := []struct {
		name        string
		runs        []string
		key         string
		value       string
		wantRuns    []string
		count       int
		open, close rune
	}{
		{name: "ascii", runs: []string{"ID {ruc}!"}, key: "ruc", value: "123", wantRuns: []string{"ID 123!"}, count: 1},
		{name: "unicode prefix", runs: []string{"Ñ {ruc}"}, key: "ruc", value: "123", wantRuns: []string{"Ñ 123"}, count: 1},
		{name: "repeated with unicode", runs: []string{"N° {ruc} — 🌱 {ruc}!"}, key: "ruc", value: "á", wantRuns: []string{"N° á — 🌱 á!"}, count: 2},
		{name: "unicode key", runs: []string{"{año}"}, key: "año", value: "2026", wantRuns: []string{"2026"}, count: 1},
		{name: "two runs", runs: []string{"Ñ {a", "ño} fin"}, key: "año", value: "2026", wantRuns: []string{"Ñ 2026", " fin"}, count: 1},
		{name: "three runs", runs: []string{"🌱 {", "códi", "go} fin"}, key: "código", value: "123", wantRuns: []string{"🌱 123", "", " fin"}, count: 1},
		{name: "empty replacement", runs: []string{"Ñ {ru", "c}!"}, key: "ruc", value: "", wantRuns: []string{"Ñ ", "!"}, count: 1},
		{name: "unicode delimiters", runs: []string{"Ñ «ruc»!"}, key: "ruc", value: "123", wantRuns: []string{"Ñ 123!"}, count: 1, open: '«', close: '»'},
		{name: "fragmented unicode delimiters", runs: []string{"Ñ «", "ru", "c»!"}, key: "ruc", value: "123", wantRuns: []string{"Ñ 123", "", "!"}, count: 1, open: '«', close: '»'},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Delimiters and parser IDs are global, so these cases run sequentially.
			oldOpen, oldClose := OpenDelimiter, CloseDelimiter
			t.Cleanup(func() { ChangeOpenCloseDelimiter(oldOpen, oldClose) })
			if tt.open == 0 {
				ChangeOpenCloseDelimiter('{', '}')
			} else {
				ChangeOpenCloseDelimiter(tt.open, tt.close)
			}
			makeXML := func(runs []string) []byte {
				return []byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t xml:space="preserve">` +
					strings.Join(runs, `</w:t></w:r><w:r><w:t xml:space="preserve">`) +
					`</w:t></w:r></w:p></w:body></w:document>`)
			}
			docBytes := makeXML(tt.runs)
			parser := NewRunParser(docBytes)
			if err := parser.Execute(); err != nil {
				t.Fatal(err)
			}
			placeholders, err := ParsePlaceholders(parser.Runs(), docBytes)
			if err != nil {
				t.Fatal(err)
			}
			if len(placeholders) != tt.count {
				t.Fatalf("placeholder count = %d, want %d", len(placeholders), tt.count)
			}
			wantLiteral := string(OpenDelimiter) + tt.key + string(CloseDelimiter)
			for _, placeholder := range placeholders {
				if got := placeholder.Text(docBytes); got != wantLiteral {
					t.Fatalf("placeholder text = %q, want %q", got, wantLiteral)
				}
			}
			replacer := NewReplacer(docBytes, placeholders)
			if err := replacer.Replace(tt.key, tt.value); err != nil {
				t.Fatal(err)
			}
			if replacer.ReplaceCount != tt.count {
				t.Errorf("replacement count = %d, want %d", replacer.ReplaceCount, tt.count)
			}
			if got, want := string(replacer.Bytes()), string(makeXML(tt.wantRuns)); got != want {
				t.Errorf("replaced XML = %s, want %s", got, want)
			}
			if err := xml.Unmarshal(replacer.Bytes(), new(interface{})); err != nil {
				t.Fatalf("invalid output XML: %v", err)
			}
		})
	}
}

func TestNestedPlaceholders(t *testing.T) {
	for _, text := range []string{"foo{bar{bcd}ef}baz", "foo{bar</w:t></w:r><w:r><w:t>{bc</w:t></w:r><w:r><w:t>d}ef</w:t></w:r><w:r><w:t>}baz"} {
		t.Run(text, func(t *testing.T) {
			doc := openTestDocument(t, text, nil)
			placeholders := doc.Placeholders()
			if len(placeholders) != 1 {
				t.Fatalf("got %d placeholders, want only the simple inner placeholder", len(placeholders))
			}
			if got := placeholders[0].Text(doc.GetFile(DocumentXml)); got != "{bcd}" {
				t.Fatalf("placeholder = %q", got)
			}
			if err := doc.Replace("bcd", "X"); err != nil {
				t.Fatal(err)
			}
			if got := doc.stripXmlTags(string(doc.GetFile(DocumentXml))); got != "foo{barXef}baz" {
				t.Fatalf("replaced text = %q, want surrounding text preserved", got)
			}
			if err := xml.Unmarshal(doc.GetFile(DocumentXml), new(interface{})); err != nil {
				t.Fatalf("invalid output XML: %v", err)
			}
		})
	}
}

func TestUnicodeDelimiterHelpers(t *testing.T) {
	oldOpen, oldClose := OpenDelimiter, CloseDelimiter
	t.Cleanup(func() { ChangeOpenCloseDelimiter(oldOpen, oldClose) })
	ChangeOpenCloseDelimiter('«', '»')
	if !IsDelimitedPlaceholder("«ruc»") {
		t.Error("Unicode delimiters not recognized")
	}
	if got := AddPlaceholderDelimiter("«ruc»"); got != "«ruc»" {
		t.Errorf("add = %q", got)
	}
	if got := RemovePlaceholderDelimiter("«ruc»"); got != "ruc" {
		t.Errorf("remove = %q", got)
	}
}
