package api

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"io"
	"strings"
	"testing"
)

func testZip(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range parts {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The generated workbook must open in Excel and, crucially, be readable back
// by our own importer so the operator can upload the file they just filled in.
func TestOutboundXlsxTemplateRoundTrip(t *testing.T) {
	data, err := buildOutboundXlsxTemplate()
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 4 || !bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		t.Fatal("template is not a ZIP/xlsx file")
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	wantParts := []string{
		"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml",
		"xl/_rels/workbook.xml.rels", "xl/worksheets/sheet1.xml", "xl/worksheets/sheet2.xml",
	}
	seen := map[string]bool{}
	for _, f := range zr.File {
		seen[f.Name] = true
	}
	for _, p := range wantParts {
		if !seen[p] {
			t.Errorf("missing xlsx part %s", p)
		}
	}

	text, err := xlsxToCSV(data)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected header + 2 sample rows, got %d lines: %q", len(lines), text)
	}
	if strings.TrimSuffix(lines[0], "\r") != strings.Join(outboundXlsxHeaders, ",") {
		t.Errorf("header = %q", lines[0])
	}
	if !strings.Contains(lines[1], "B202612-01") || !strings.Contains(lines[1], "dlr-1a2b3c") {
		t.Errorf("sample row lost values: %q", lines[1])
	}
	// An empty code cell must survive as an empty CSV column, not shift dealer_id.
	if !strings.HasPrefix(strings.TrimSuffix(lines[1], "\r"), "B202612-01,,") {
		t.Errorf("column alignment broken: %q", lines[1])
	}
}

// Excel re-saves edited files with a sharedStrings table and numeric cells.
// The importer has to understand that shape, not just our own inline strings.
func TestXlsxToCSVSharedStrings(t *testing.T) {
	data := testZip(t, map[string]string{
		"xl/sharedStrings.xml": `<?xml version="1.0" encoding="UTF-8"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="4" uniqueCount="4">
<si><t>batch_no</t></si><si><t>dealer_id</t></si><si><t>B-100</t></si><si><t>dlr-1</t></si>
</sst>`,
		"xl/worksheets/sheet1.xml": `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>
<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row>
<row r="2"><c r="A2" t="s"><v>2</v></c><c r="B2" t="s"><v>3</v></c></row>
</sheetData></worksheet>`,
	})
	text, err := xlsxToCSV(data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "\r") {
		text = strings.ReplaceAll(text, "\r", "")
	}
	if text != "batch_no,dealer_id\nB-100,dlr-1\n" {
		t.Fatalf("sharedStrings CSV = %q", text)
	}
}

func TestXlsxColNameIndex(t *testing.T) {
	for i, want := range []string{"A", "B", "Z", "AA", "AB", "ZZ", "AAA"} {
		idx := []int{0, 1, 25, 26, 27, 701, 702}[i]
		if got := xlsxColName(idx); got != want {
			t.Errorf("xlsxColName(%d) = %q, want %q", idx, got, want)
		}
		if got := xlsxColIndex(want + "12"); got != idx {
			t.Errorf("xlsxColIndex(%q) = %d, want %d", want+"12", got, idx)
		}
	}
}

func TestDecodeInboundSpreadsheet(t *testing.T) {
	template, err := buildOutboundXlsxTemplate()
	if err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString(template)
	text, err := decodeInboundSpreadsheet("", "data:application/vnd.openxmlformats-officedocument.spreadsheetml.sheet;base64,"+encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "batch_no,code,dealer_id") {
		t.Errorf("data URL decode produced %q", text)
	}
	if _, err := decodeInboundSpreadsheet("a,b", encoded); err == nil {
		t.Error("providing both csvText and xlsxBase64 must be rejected")
	}
	if text, err := decodeInboundSpreadsheet("a,b\n1,2", ""); err != nil || text != "a,b\n1,2" {
		t.Errorf("plain CSV passthrough = %q / %v", text, err)
	}
}
