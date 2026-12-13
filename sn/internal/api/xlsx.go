package api

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/csv"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// A real .xlsx without adding a dependency: the format is just a ZIP of a few
// OOXML parts. We write inline strings (no sharedStrings table) so Excel, WPS
// and LibreOffice all open it, and we read back both inline strings and the
// sharedStrings form that Excel itself produces when the operator saves the
// filled-in sheet.
const xlsxMime = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

var (
	outboundXlsxHeaders = []string{"batch_no", "code", "dealer_id", "policy_id", "outbound_date"}
	outboundXlsxSamples = [][]string{
		{"B202612-01", "", "dlr-1a2b3c", "wrp-12m-v1", "2026-12-08"},
		{"B202612-02", "SN-XXXX-XXXX-XXXX-CC", "dlr-1a2b3c", "wrp-12m-v1", "2026-12-08"},
	}
	outboundXlsxGuide = [][]string{
		{"列名", "填写说明"},
		{"batch_no", "生产批次号。与 code 二选一必填；留空 code 表示整批出库。"},
		{"code", "单枚防伪码。填了 code 则只出库这一枚，优先级高于 batch_no。"},
		{"dealer_id", "必填。经销商 ID，必须是主数据中处于 active 合同状态的记录。"},
		{"policy_id", "可留空。留空时沿用批次默认保修政策。"},
		{"outbound_date", "出库日期，格式 YYYY-MM-DD；留空则取当天。"},
		{"", ""},
		{"注意", "第 1 行是表头，请勿修改或删除；示例行请替换成实际数据。"},
		{"注意", "作废（revoked）的码会被自动跳过，不会产生出库事件。"},
		{"注意", "每一行独立处理：某一行失败不会回滚其他已成功的行。"},
	}
)

func xmlEscapeText(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

// xlsxColName turns a zero-based column index into A, B, ... Z, AA, ...
func xlsxColName(n int) string {
	name := ""
	for n >= 0 {
		name = string(rune('A'+n%26)) + name
		n = n/26 - 1
	}
	return name
}

// xlsxColIndex is the inverse of xlsxColName for a cell reference such as
// "AB12". Excel writes column letters in upper case; lower case is tolerated.
func xlsxColIndex(ref string) int {
	n := 0
	seen := false
	for i := 0; i < len(ref); i++ {
		ch := ref[i]
		switch {
		case ch >= 'A' && ch <= 'Z':
			n = n*26 + int(ch-'A'+1)
			seen = true
		case ch >= 'a' && ch <= 'z':
			n = n*26 + int(ch-'a'+1)
			seen = true
		default:
			if seen {
				return n - 1
			}
			return -1
		}
	}
	if !seen {
		return -1
	}
	return n - 1
}

func buildXlsxSheetXML(rows [][]string, widths []int, freezeHeader, autoFilter bool) string {
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	sb.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	if freezeHeader {
		sb.WriteString(`<sheetViews><sheetView workbookViewId="0"><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/></sheetView></sheetViews>`)
	}
	if len(widths) > 0 {
		sb.WriteString(`<cols>`)
		for i, w := range widths {
			sb.WriteString(fmt.Sprintf(`<col min="%d" max="%d" width="%d" customWidth="1"/>`, i+1, i+1, w))
		}
		sb.WriteString(`</cols>`)
	}
	sb.WriteString(`<sheetData>`)
	for ri, row := range rows {
		sb.WriteString(fmt.Sprintf(`<row r="%d">`, ri+1))
		for ci, value := range row {
			// Empty cells can be omitted: the reader below positions every value
			// by its cell reference, so column alignment survives.
			if value == "" {
				continue
			}
			sb.WriteString(fmt.Sprintf(`<c r="%s%d" t="inlineStr"><is><t>%s</t></is></c>`,
				xlsxColName(ci), ri+1, xmlEscapeText(value)))
		}
		sb.WriteString(`</row>`)
	}
	sb.WriteString(`</sheetData>`)
	if autoFilter && len(rows) > 0 {
		width := 0
		for _, row := range rows {
			if len(row) > width {
				width = len(row)
			}
		}
		if width > 0 {
			sb.WriteString(fmt.Sprintf(`<autoFilter ref="A1:%s%d"/>`, xlsxColName(width-1), len(rows)))
		}
	}
	sb.WriteString(`</worksheet>`)
	return sb.String()
}

// buildOutboundXlsxTemplate produces two sheets: the fillable outbound sheet
// and a short in-file guide. No styles.xml is emitted on purpose — a minimal
// part set is far less likely to trigger Excel's "unreadable content" repair.
func buildOutboundXlsxTemplate() ([]byte, error) {
	sheetRows := append([][]string{outboundXlsxHeaders}, outboundXlsxSamples...)
	parts := []struct{ name, content string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>
<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
<Override PartName="/xl/worksheets/sheet2.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
</Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>
</Relationships>`},
		{"xl/workbook.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<sheets><sheet name="出库单" sheetId="1" r:id="rId1"/><sheet name="填写说明" sheetId="2" r:id="rId2"/></sheets>
</workbook>`},
		{"xl/_rels/workbook.xml.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet2.xml"/>
</Relationships>`},
		{"xl/worksheets/sheet1.xml", buildXlsxSheetXML(sheetRows, []int{22, 30, 22, 22, 18}, true, true)},
		{"xl/worksheets/sheet2.xml", buildXlsxSheetXML(outboundXlsxGuide, []int{18, 78}, false, false)},
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, part := range parts {
		w, err := zw.Create(part.name)
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, part.content); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func readZipPart(f *zip.File) (string, error) {
	rc, err := f.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, 8<<20))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

type xlsxSharedStrings struct {
	Items []struct {
		Texts []string `xml:"t"`
		Runs  []struct {
			Text string `xml:"t"`
		} `xml:"r"`
	} `xml:"si"`
}

type xlsxSheetData struct {
	Rows []struct {
		Cells []struct {
			Ref  string `xml:"r,attr"`
			Type string `xml:"t,attr"`
			V    string `xml:"v"`
			IS   struct {
				Text string `xml:"t"`
			} `xml:"is"`
		} `xml:"c"`
	} `xml:"sheetData>row"`
}

// xlsxToCSV extracts the first worksheet of an .xlsx and re-serialises it as
// CSV. Reusing parseOutboundCSV on the result means one set of header and row
// validation for both CSV and Excel uploads.
func xlsxToCSV(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("not a valid .xlsx file: %w", err)
	}
	var sheet, shared string
	for _, f := range zr.File {
		if f.Name == "xl/worksheets/sheet1.xml" {
			sheet, err = readZipPart(f)
			if err != nil {
				return "", err
			}
		}
		if f.Name == "xl/sharedStrings.xml" {
			shared, err = readZipPart(f)
			if err != nil {
				return "", err
			}
		}
	}
	if sheet == "" {
		// Excel may rename worksheets when the operator re-saves the file.
		for _, f := range zr.File {
			if strings.HasPrefix(f.Name, "xl/worksheets/") && strings.HasSuffix(f.Name, ".xml") {
				sheet, err = readZipPart(f)
				if err != nil {
					return "", err
				}
				break
			}
		}
	}
	if sheet == "" {
		return "", fmt.Errorf("xlsx contains no worksheet")
	}

	sharedValues := []string{}
	if shared != "" {
		var sst xlsxSharedStrings
		if err := xml.Unmarshal([]byte(shared), &sst); err != nil {
			return "", fmt.Errorf("invalid sharedStrings.xml: %w", err)
		}
		for _, item := range sst.Items {
			var sb strings.Builder
			for _, t := range item.Texts {
				sb.WriteString(t)
			}
			for _, r := range item.Runs {
				sb.WriteString(r.Text)
			}
			sharedValues = append(sharedValues, sb.String())
		}
	}

	var sd xlsxSheetData
	if err := xml.Unmarshal([]byte(sheet), &sd); err != nil {
		return "", fmt.Errorf("invalid worksheet XML: %w", err)
	}
	rows := [][]string{}
	for _, row := range sd.Rows {
		cells := map[int]string{}
		width := 0
		for i, cell := range row.Cells {
			col := xlsxColIndex(cell.Ref)
			if col < 0 {
				col = i
			}
			value := ""
			switch cell.Type {
			case "inlineStr":
				value = cell.IS.Text
			case "s":
				idx, convErr := strconv.Atoi(strings.TrimSpace(cell.V))
				if convErr == nil && idx >= 0 && idx < len(sharedValues) {
					value = sharedValues[idx]
				}
			case "b":
				value = cell.V
			default:
				value = cell.V
			}
			cells[col] = value
			if col+1 > width {
				width = col + 1
			}
		}
		if width == 0 {
			continue
		}
		out := make([]string, width)
		blank := true
		for col, value := range cells {
			out[col] = value
			if strings.TrimSpace(value) != "" {
				blank = false
			}
		}
		if !blank {
			rows = append(rows, out)
		}
	}
	if len(rows) == 0 {
		return "", fmt.Errorf("worksheet contains no data rows")
	}

	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	for _, row := range rows {
		if err := cw.Write(row); err != nil {
			return "", err
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// decodeInboundSpreadsheet turns either a pasted CSV or an uploaded .xlsx into
// the single CSV text that parseOutboundCSV already validates.
func decodeInboundSpreadsheet(csvText, xlsxBase64 string) (string, error) {
	if xlsxBase64 == "" {
		return csvText, nil
	}
	if strings.TrimSpace(csvText) != "" {
		return "", fmt.Errorf("provide either csvText or xlsxBase64, not both")
	}
	// A browser FileReader may hand us a data URL; strip its prefix.
	if i := strings.Index(xlsxBase64, ","); i >= 0 && strings.HasPrefix(xlsxBase64, "data:") {
		xlsxBase64 = xlsxBase64[i+1:]
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(xlsxBase64))
	if err != nil {
		return "", fmt.Errorf("xlsxBase64 is not valid base64: %w", err)
	}
	if len(raw) > 8<<20 {
		return "", fmt.Errorf("xlsx file is too large (max 8 MiB)")
	}
	return xlsxToCSV(raw)
}
