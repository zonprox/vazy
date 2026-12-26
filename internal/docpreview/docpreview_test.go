package docpreview

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"unicode/utf16"
)

func mustU16(t *testing.T, v int) uint16 {
	t.Helper()
	if v < 0 || v > math.MaxUint16 {
		t.Fatalf("int %d out of uint16 range", v)
		return 0
	}
	return uint16(v)
}

func mustU32(t *testing.T, v int) uint32 {
	t.Helper()
	if v < 0 || v > math.MaxUint32 {
		t.Fatalf("int %d out of uint32 range", v)
		return 0
	}
	return uint32(v)
}

func buildZipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

// buildMinimalOLE2 builds a valid MS-CFB (OLE2) binary with named streams stored as regular sectors.
func buildMinimalOLE2(t *testing.T, streams map[string][]byte) []byte {
	t.Helper()
	const sectSize = 512

	type sEntry struct {
		name string
		data []byte
	}
	ordered := make([]sEntry, 0, len(streams))
	for k, v := range streams {
		ordered = append(ordered, sEntry{name: k, data: v})
	}

	// Sector layout:
	// 0: FAT
	// 1: Directory
	// 2..: Stream sectors
	var fat []uint32
	fat = append(fat, 0xFFFFFFFD)    // sector 0 = FAT
	fat = append(fat, cfbEndOfChain) // sector 1 = Directory

	var streamSectors [][]byte
	dirEntries := make([]byte, sectSize)

	writeDir := func(slot int, name string, objType byte, startSect uint32, size uint32) {
		ent := dirEntries[slot*128 : (slot+1)*128]
		u16 := utf16.Encode([]rune(name))
		for i, u := range u16 {
			binary.LittleEndian.PutUint16(ent[i*2:i*2+2], u)
		}
		binary.LittleEndian.PutUint16(ent[64:66], mustU16(t, (len(u16)+1)*2))
		ent[66] = objType
		binary.LittleEndian.PutUint32(ent[116:120], startSect)
		binary.LittleEndian.PutUint32(ent[120:124], size)
	}

	writeDir(0, "Root Entry", 5, cfbEndOfChain, 0)
	nextSect := uint32(2)
	for idx, se := range ordered {
		startSect := nextSect
		nSects := max((len(se.data)+sectSize-1)/sectSize, 1)
		for s := range nSects {
			chunk := make([]byte, sectSize)
			start := s * sectSize
			if start < len(se.data) {
				copy(chunk, se.data[start:min(start+sectSize, len(se.data))])
			}
			streamSectors = append(streamSectors, chunk)
			if s+1 < nSects {
				fat = append(fat, nextSect+1)
			} else {
				fat = append(fat, cfbEndOfChain)
			}
			nextSect++
		}
		writeDir(idx+1, se.name, 2, startSect, mustU32(t, len(se.data)))
	}

	// Header (512 bytes)
	header := make([]byte, sectSize)
	copy(header[0:8], ole2Magic)
	binary.LittleEndian.PutUint16(header[24:26], 0x003E) // minor version
	binary.LittleEndian.PutUint16(header[26:28], 0x0003) // major version 3
	binary.LittleEndian.PutUint16(header[28:30], 0xFFFE) // little-endian
	binary.LittleEndian.PutUint16(header[30:32], 9)      // 512-byte sectors
	binary.LittleEndian.PutUint16(header[32:34], 6)      // 64-byte mini sectors
	binary.LittleEndian.PutUint32(header[44:48], 1)      // 1 FAT sector
	binary.LittleEndian.PutUint32(header[48:52], 1)      // first dir sector = 1
	binary.LittleEndian.PutUint32(header[56:60], 0)      // miniCutoff = 0 (always regular sectors)
	binary.LittleEndian.PutUint32(header[60:64], cfbEndOfChain)
	binary.LittleEndian.PutUint32(header[68:72], cfbEndOfChain)
	binary.LittleEndian.PutUint32(header[76:80], 0) // DIFAT[0] = sector 0 (FAT)
	for i := 1; i < 109; i++ {
		binary.LittleEndian.PutUint32(header[76+i*4:76+i*4+4], cfbFreeSect)
	}

	fatSect := make([]byte, sectSize)
	for i := range sectSize / 4 {
		v := uint32(cfbFreeSect)
		if i < len(fat) {
			v = fat[i]
		}
		binary.LittleEndian.PutUint32(fatSect[i*4:i*4+4], v)
	}

	var out bytes.Buffer
	out.Write(header)
	out.Write(fatSect)
	out.Write(dirEntries)
	for _, s := range streamSectors {
		out.Write(s)
	}
	return out.Bytes()
}

func appendBIFFRecord(t *testing.T, dst *bytes.Buffer, id uint16, payload []byte) {
	t.Helper()
	var hdr [4]byte
	binary.LittleEndian.PutUint16(hdr[0:2], id)
	binary.LittleEndian.PutUint16(hdr[2:4], mustU16(t, len(payload)))
	dst.Write(hdr[:])
	dst.Write(payload)
}

func TestExtractCSVAndTSV(t *testing.T) {
	t.Parallel()

	csvData := "\xEF\xBB\xBFTên sản phẩm;Số lượng;Giá\nCà phê sữa;2;35000\nTrà đào;1;40000\n"
	res, err := Extract("baogia.csv", "text/csv", []byte(csvData))
	if err != nil {
		t.Fatalf("Extract CSV: %v", err)
	}
	if res.Kind != KindTable || len(res.Sheets) != 1 {
		t.Fatalf("unexpected CSV result: %+v", res)
	}
	sh := res.Sheets[0]
	if len(sh.Headers) != 3 || sh.Headers[0] != "Tên sản phẩm" || len(sh.Rows) != 2 || sh.Rows[0][2] != "35000" {
		t.Fatalf("unexpected CSV sheet: %+v", sh)
	}

	tsvData := "ColA\tColB\nAlpha\t100\n"
	resTSV, err := Extract("data.tsv", "text/tab-separated-values", []byte(tsvData))
	if err != nil {
		t.Fatalf("Extract TSV: %v", err)
	}
	if resTSV.Sheets[0].Headers[1] != "ColB" || resTSV.Sheets[0].Rows[0][0] != "Alpha" {
		t.Fatalf("unexpected TSV sheet: %+v", resTSV.Sheets[0])
	}
}

func TestExtractXLSXMultiSheetAndDates(t *testing.T) {
	t.Parallel()

	raw := buildZipBytes(t, map[string]string{
		"xl/workbook.xml": `<?xml version="1.0" encoding="UTF-8"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <sheets>
    <sheet name="Doanh thu" sheetId="1" r:id="rId1"/>
    <sheet name="Ghi chú" sheetId="2" r:id="rId2"/>
  </sheets>
</workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Target="worksheets/sheet1.xml"/>
  <Relationship Id="rId2" Target="worksheets/sheet2.xml"/>
</Relationships>`,
		"xl/sharedStrings.xml": `<?xml version="1.0" encoding="UTF-8"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <si><t>Ngày</t></si>
  <si><t>Khách hàng</t></si>
  <si><r><t>Công ty </t></r><r><t>Vazy</t></r></si>
</sst>`,
		"xl/styles.xml": `<?xml version="1.0" encoding="UTF-8"?>
<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <cellXfs count="2">
    <xf numFmtId="0"/>
    <xf numFmtId="14"/>
  </cellXfs>
</styleSheet>`,
		"xl/worksheets/sheet1.xml": `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1">
      <c r="A1" t="s"><v>0</v></c>
      <c r="B1" t="s"><v>1</v></c>
      <c r="C1" t="inlineStr"><is><t>Đã thanh toán</t></is></c>
    </row>
    <row r="2">
      <c r="A2" s="1"><v>46022</v></c>
      <c r="B2" t="s"><v>2</v></c>
      <c r="C2" t="b"><v>1</v></c>
    </row>
  </sheetData>
</worksheet>`,
		"xl/worksheets/sheet2.xml": `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1"><c r="A1" t="inlineStr"><is><t>Mục</t></is></c></row>
    <row r="2"><c r="A2" t="inlineStr"><is><t>Kiểm tra cuối tháng</t></is></c></row>
  </sheetData>
</worksheet>`,
	})

	res, err := Extract("report.xlsx", "", raw)
	if err != nil {
		t.Fatalf("Extract XLSX: %v", err)
	}
	if res.Kind != KindTable || len(res.Sheets) != 2 {
		t.Fatalf("unexpected XLSX result: %+v", res)
	}
	s0 := res.Sheets[0]
	if s0.Name != "Doanh thu" || s0.Headers[0] != "Ngày" || s0.Headers[2] != "Đã thanh toán" {
		t.Fatalf("unexpected sheet 0 headers: %+v", s0)
	}
	if s0.Rows[0][0] != "2025-12-31" || s0.Rows[0][1] != "Công ty Vazy" || s0.Rows[0][2] != "TRUE" {
		t.Fatalf("unexpected sheet 0 row 0: %+v", s0.Rows[0])
	}
	if res.Sheets[1].Name != "Ghi chú" || res.Sheets[1].Rows[0][0] != "Kiểm tra cuối tháng" {
		t.Fatalf("unexpected sheet 1: %+v", res.Sheets[1])
	}
}

func TestExtractDOCXAndPPTX(t *testing.T) {
	t.Parallel()

	docxRaw := buildZipBytes(t, map[string]string{
		"word/document.xml": `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>Hợp đồng dịch vụ</w:t></w:r></w:p>
    <w:p><w:r><w:t>Điều khoản thanh toán trong 7 ngày.</w:t></w:r></w:p>
    <w:p><w:pPr><w:numPr><w:ilvl w:val="0"/></w:numPr></w:pPr><w:r><w:t>Bàn giao bản vẽ</w:t></w:r></w:p>
    <w:tbl>
      <w:tr><w:tc><w:p><w:r><w:t>Hạng mục</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>Chi phí</w:t></w:r></w:p></w:tc></w:tr>
      <w:tr><w:tc><w:p><w:r><w:t>Thiết kế</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>10.000.000đ</w:t></w:r></w:p></w:tc></w:tr>
    </w:tbl>
  </w:body>
</w:document>`,
	})

	docRes, err := Extract("hopdong.docx", "", docxRaw)
	if err != nil {
		t.Fatalf("Extract DOCX: %v", err)
	}
	if docRes.Kind != KindDocument || len(docRes.Pages) != 1 || len(docRes.Pages[0].Blocks) != 4 {
		t.Fatalf("unexpected DOCX result: %+v", docRes)
	}
	blks := docRes.Pages[0].Blocks
	if blks[0].Type != "heading" || blks[0].Level != 1 || blks[0].Text != "Hợp đồng dịch vụ" {
		t.Fatalf("unexpected heading block: %+v", blks[0])
	}
	if blks[2].Type != "list_item" || blks[3].Type != "table" || blks[3].Rows[1][1] != "10.000.000đ" {
		t.Fatalf("unexpected list/table blocks: %+v", blks[2:])
	}

	pptxRaw := buildZipBytes(t, map[string]string{
		"ppt/presentation.xml":  `<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"/>`,
		"ppt/slides/slide1.xml": `<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:p><a:r><a:t>Kế hoạch Quý 1</a:t></a:r></a:p><a:p><a:r><a:t>Tăng trưởng 30%</a:t></a:r></a:p></p:sld>`,
	})
	pptRes, err := Extract("deck.pptx", "", pptxRaw)
	if err != nil {
		t.Fatalf("Extract PPTX: %v", err)
	}
	if len(pptRes.Pages) != 1 || pptRes.Pages[0].Label != "Slide 1" || pptRes.Pages[0].Blocks[0].Text != "Kế hoạch Quý 1" {
		t.Fatalf("unexpected PPTX result: %+v", pptRes)
	}
}

func TestExtractLegacyOLE2XLSAndDOC(t *testing.T) {
	t.Parallel()

	// Build minimal valid BIFF8 Workbook stream for .xls.
	var wb bytes.Buffer
	appendBIFFRecord(t, &wb, 0x0809, make([]byte, 16)) // Globals BOF
	// Placeholder BOUNDSHEET whose offset we'll patch right after writing Globals EOF.
	bsPos := wb.Len()
	bsPayload := make([]byte, 8+len("Kho"))
	bsPayload[6] = byte(len("Kho"))
	bsPayload[7] = 0x00 // Latin-1
	copy(bsPayload[8:], "Kho")
	appendBIFFRecord(t, &wb, 0x0085, bsPayload)
	appendBIFFRecord(t, &wb, 0x000A, nil) // Globals EOF

	sheetOff := mustU32(t, wb.Len())
	wbBytes := wb.Bytes()
	binary.LittleEndian.PutUint32(wbBytes[bsPos+4:bsPos+8], sheetOff)

	appendBIFFRecord(t, &wb, 0x0809, make([]byte, 16)) // Sheet BOF
	// Row 0, Col 0 LABEL: "SanPham"
	label0 := []byte{0, 0, 0, 0, 0, 0, 7, 0, 0, 'S', 'a', 'n', 'P', 'h', 'a', 'm'}
	appendBIFFRecord(t, &wb, 0x0204, label0)
	// Row 0, Col 1 LABEL: "SL"
	label1 := []byte{0, 0, 1, 0, 0, 0, 2, 0, 0, 'S', 'L'}
	appendBIFFRecord(t, &wb, 0x0204, label1)
	// Row 1, Col 0 LABEL: "Laptop"
	label2 := []byte{1, 0, 0, 0, 0, 0, 6, 0, 0, 'L', 'a', 'p', 't', 'o', 'p'}
	appendBIFFRecord(t, &wb, 0x0204, label2)
	// Row 1, Col 1 RK: integer 15 -> (15 << 2) | 0x02
	var rkRec [10]byte
	binary.LittleEndian.PutUint16(rkRec[0:2], 1)
	binary.LittleEndian.PutUint16(rkRec[2:4], 1)
	binary.LittleEndian.PutUint32(rkRec[6:10], (15<<2)|0x02)
	appendBIFFRecord(t, &wb, 0x027E, rkRec[:])
	appendBIFFRecord(t, &wb, 0x000A, nil) // Sheet EOF

	xlsBytes := buildMinimalOLE2(t, map[string][]byte{"Workbook": wb.Bytes()})
	xlsRes, err := Extract("tonkho.xls", "", xlsBytes)
	if err != nil {
		t.Fatalf("Extract XLS: %v", err)
	}
	if xlsRes.Kind != KindTable || len(xlsRes.Sheets) != 1 || xlsRes.Sheets[0].Name != "Kho" {
		t.Fatalf("unexpected XLS result: %+v", xlsRes)
	}
	if xlsRes.Sheets[0].Headers[0] != "SanPham" || xlsRes.Sheets[0].Rows[0][0] != "Laptop" || xlsRes.Sheets[0].Rows[0][1] != "15" {
		t.Fatalf("unexpected XLS data: %+v", xlsRes.Sheets[0])
	}

	// Build minimal valid Word 97-2003 OLE2 .doc with UTF-16LE Vietnamese piece table.
	textStr := "Biên bản nghiệm thu\rHoàn tất giai đoạn 1"
	u16 := utf16.Encode([]rune(textStr))
	textBytes := make([]byte, len(u16)*2)
	for i, u := range u16 {
		binary.LittleEndian.PutUint16(textBytes[i*2:i*2+2], u)
	}
	wordDoc := make([]byte, 0x0200+len(textBytes))
	binary.LittleEndian.PutUint16(wordDoc[0:2], 0xA5EC)
	binary.LittleEndian.PutUint16(wordDoc[10:12], 0x0200) // use 1Table
	copy(wordDoc[0x0200:], textBytes)

	// Build 1Table CLX with 1 UTF-16LE piece pointing to fc=0x0200.
	var clx bytes.Buffer
	clx.WriteByte(0x02) // Pcdt
	var pcdtLen [4]byte
	binary.LittleEndian.PutUint32(pcdtLen[:], 4*2+8) // 2 CPs + 1 PCD
	clx.Write(pcdtLen[:])
	var cp [4]byte
	binary.LittleEndian.PutUint32(cp[:], 0)
	clx.Write(cp[:])
	binary.LittleEndian.PutUint32(cp[:], mustU32(t, len(u16)))
	clx.Write(cp[:])
	var pcd [8]byte
	binary.LittleEndian.PutUint32(pcd[2:6], 0x0200) // bit 30 = 0 => UTF-16LE
	clx.Write(pcd[:])

	binary.LittleEndian.PutUint32(wordDoc[0x01A2:0x01A6], 0)                     // fcClx
	binary.LittleEndian.PutUint32(wordDoc[0x01A6:0x01AA], mustU32(t, clx.Len())) // lcbClx

	docBytes := buildMinimalOLE2(t, map[string][]byte{
		"WordDocument": wordDoc,
		"1Table":       clx.Bytes(),
	})
	docRes, err := Extract("bienban.doc", "", docBytes)
	if err != nil {
		t.Fatalf("Extract DOC: %v", err)
	}
	if len(docRes.Pages) != 1 || len(docRes.Pages[0].Blocks) < 2 {
		t.Fatalf("unexpected DOC result: %+v", docRes)
	}
	if docRes.Pages[0].Blocks[0].Text != "Biên bản nghiệm thu" || docRes.Pages[0].Blocks[1].Text != "Hoàn tất giai đoạn 1" {
		t.Fatalf("unexpected DOC blocks: %+v", docRes.Pages[0].Blocks)
	}
}

func TestExtractPDFCompressedWithToUnicodeAndScannedFallback(t *testing.T) {
	t.Parallel()

	// Compress a PDF content stream using FlateDecode with ToUnicode CMap for Vietnamese.
	var compStream bytes.Buffer
	zw := zlib.NewWriter(&compStream)
	_, _ = zw.Write([]byte("BT /F1 12 Tf 72 720 Td <00010002> Tj 0 -18 Td (Total: 500k) Tj ET"))
	_ = zw.Close()

	cmapRaw := `/CIDInit /ProcSet findresource begin
begincmap
2 beginbfchar
<0001> <0056>
<0002> <1EC7>
endbfchar
endcmap`

	pdfBuf := bytes.NewBufferString("%PDF-1.7\n")
	pdfBuf.WriteString("1 0 obj << /Type /Pages /Kids [2 0 R] /Count 1 >> endobj\n")
	pdfBuf.WriteString("2 0 obj << /Type /Page /Parent 1 0 R /Resources << /Font << /F1 4 0 R >> >> /Contents 3 0 R >> endobj\n")
	fmt.Fprintf(pdfBuf, "3 0 obj << /Filter /FlateDecode /Length %d >> stream\n", compStream.Len())
	pdfBuf.Write(compStream.Bytes())
	pdfBuf.WriteString("\nendstream endobj\n")
	pdfBuf.WriteString("4 0 obj << /Type /Font /Subtype /Type0 /ToUnicode 5 0 R >> endobj\n")
	fmt.Fprintf(pdfBuf, "5 0 obj << /Length %d >> stream\n%s\nendstream endobj\n", len(cmapRaw), cmapRaw)
	pdfBuf.WriteString("%%EOF\n")

	res, err := Extract("invoice.pdf", "application/pdf", pdfBuf.Bytes())
	if err != nil {
		t.Fatalf("Extract PDF: %v", err)
	}
	if res.Kind != KindDocument || len(res.Pages) != 1 {
		t.Fatalf("unexpected PDF result: %+v", res)
	}
	if !strings.Contains(res.Pages[0].Text, "Vệ") || !strings.Contains(res.Pages[0].Text, "Total: 500k") {
		t.Fatalf("expected Vietnamese CMap & ASCII text in PDF page, got %q", res.Pages[0].Text)
	}

	// Scanned PDF (image only, no text) returns notice="scanned_pdf_no_text" without error.
	scannedPDF := []byte("%PDF-1.7\n1 0 obj << /Type /Pages /Kids [2 0 R] /Count 1 >> endobj\n2 0 obj << /Type /Page /Parent 1 0 R >> endobj\n%%EOF\n")
	scannedRes, err := Extract("scan.pdf", "application/pdf", scannedPDF)
	if err != nil {
		t.Fatalf("Extract scanned PDF: %v", err)
	}
	if scannedRes.Notice != "scanned_pdf_no_text" {
		t.Fatalf("expected scanned_pdf_no_text notice, got %+v", scannedRes)
	}
}

func TestExtractTextJSONAndPlainTextHelper(t *testing.T) {
	t.Parallel()

	res, err := Extract("config.json", "application/json", []byte(`{"b":1,"a":"Xin chào"}`))
	if err != nil {
		t.Fatalf("Extract JSON: %v", err)
	}
	if res.Kind != KindText || res.Language != "json" || !strings.Contains(res.Text, "\n  \"a\": \"Xin chào\"") {
		t.Fatalf("unexpected JSON preview: %+v", res)
	}

	plain, ok := ExtractPlainText("config.json", "application/json", []byte(`{"k":"v"}`), 500)
	if !ok || !strings.Contains(plain, `"k": "v"`) {
		t.Fatalf("unexpected ExtractPlainText: ok=%v text=%q", ok, plain)
	}

	if _, err := Extract("archive.bin", "application/octet-stream", []byte{0x01, 0x02, 0x03, 0x04}); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("expected ErrUnsupportedFormat, got %v", err)
	}
}

func TestExtractPDFDoesNotHangOrOOMOnStrayDelimitersAndInlineImages(t *testing.T) {
	t.Parallel()

	// Regression test for infinite allocation loop in PDF content stream tokenization
	// when encountering stray ')', single '>', '{', '}', or binary inline images (BI ... ID ... EI).
	contentStream := []byte(
		"q ) > { } >> << ) > { } " +
			"BI /W 2 /H 2 /BPC 8 /CS /G ID \x29\x3e\x7b\x7d\x28BT\x00 EI " +
			"BT /F1 12 Tf 72 720 Td (Bao cao quy 4) Tj ET " +
			") > { } (unterminated trailing literal",
	)
	var compStream bytes.Buffer
	zw := zlib.NewWriter(&compStream)
	_, _ = zw.Write(contentStream)
	_ = zw.Close()

	pdfBuf := bytes.NewBufferString("%PDF-1.7\n")
	pdfBuf.WriteString("1 0 obj << /Type /Pages /Kids [2 0 R] /Count 1 >> endobj\n")
	pdfBuf.WriteString("2 0 obj << /Type /Page /Parent 1 0 R /Contents 3 0 R >> endobj\n")
	fmt.Fprintf(pdfBuf, "3 0 obj << /Filter /FlateDecode /Length %d >> stream\n", compStream.Len())
	pdfBuf.Write(compStream.Bytes())
	pdfBuf.WriteString("\nendstream endobj\n%%EOF\n")

	res, err := Extract("delimiters.pdf", "application/pdf", pdfBuf.Bytes())
	if err != nil {
		t.Fatalf("Extract PDF with stray delimiters: %v", err)
	}
	if res.Kind != KindDocument || len(res.Pages) != 1 {
		t.Fatalf("unexpected PDF result: %+v", res)
	}
	if !strings.Contains(res.Pages[0].Text, "Bao cao quy 4") {
		t.Fatalf("expected extracted text after stray delimiters and inline image, got %q", res.Pages[0].Text)
	}
}

func TestExtractPDFMalformedObjStmAndCyclicPagesBounded(t *testing.T) {
	t.Parallel()

	var objStm bytes.Buffer
	zw := zlib.NewWriter(&objStm)
	_, _ = zw.Write([]byte("10 0 << /Type /Page /Contents 11 0 R >>"))
	_ = zw.Close()

	pdfBuf := bytes.NewBufferString("%PDF-1.7\n")
	// Cyclic /Pages tree referencing itself + malformed huge /N in ObjStm.
	pdfBuf.WriteString("1 0 obj << /Type /Pages /Kids [1 0 R 2 0 R] /Count 2 >> endobj\n")
	pdfBuf.WriteString("2 0 obj << /Type /Page /Parent 1 0 R /Contents 3 0 R >> endobj\n")
	pdfBuf.WriteString("3 0 obj << /Length 28 >> stream\nBT (Safe Cyclic PDF) Tj ET\nendstream endobj\n")
	fmt.Fprintf(pdfBuf, "4 0 obj << /Type /ObjStm /Filter /FlateDecode /N 999999999 /First 5 /Length %d >> stream\n", objStm.Len())
	pdfBuf.Write(objStm.Bytes())
	pdfBuf.WriteString("\nendstream endobj\n%%EOF\n")

	res, err := Extract("malformed.pdf", "application/pdf", pdfBuf.Bytes())
	if err != nil {
		t.Fatalf("Extract malformed PDF: %v", err)
	}
	if len(res.Pages) != 1 || !strings.Contains(res.Pages[0].Text, "Safe Cyclic PDF") {
		t.Fatalf("unexpected malformed PDF result: %+v", res)
	}
}

func TestExtractXLSXStreamingLargeWorkbookBoundedMemory(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	addFile := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}

	addFile("xl/workbook.xml", `<?xml version="1.0"?><workbook><sheets><sheet name="Ledger" sheetId="1" r:id="rId1" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"/></sheets></workbook>`)
	addFile("xl/_rels/workbook.xml.rels", `<?xml version="1.0"?><Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`)
	// Include phonetic ruby guide (<rPh>) to verify it is stripped from shared strings.
	addFile("xl/sharedStrings.xml", `<?xml version="1.0"?><sst><si><t>Ma SP</t><rPh sb="0" eb="1"><t>PHONETIC</t></rPh></si><si><t>So luong</t></si><si><r><t>Hang </t></r><r><t>hoa</t></r></si></sst>`)

	var sheetXML strings.Builder
	sheetXML.WriteString(`<?xml version="1.0"?><worksheet><sheetData>`)
	sheetXML.WriteString(`<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row>`)
	const totalDataRows = 1500
	for i := 1; i <= totalDataRows; i++ {
		fmt.Fprintf(&sheetXML, `<row r="%d"><c r="A%d" t="s"><v>2</v></c><c r="B%d"><v>%d</v></c></row>`, i+1, i+1, i+1, i*10)
	}
	sheetXML.WriteString(`</sheetData></worksheet>`)
	addFile("xl/worksheets/sheet1.xml", sheetXML.String())
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}

	res, err := Extract("ledger.xlsx", "", buf.Bytes())
	if err != nil {
		t.Fatalf("Extract large XLSX: %v", err)
	}
	if !res.Truncated || len(res.Sheets) != 1 {
		t.Fatalf("expected truncated 1-sheet XLSX result, got truncated=%v sheets=%d", res.Truncated, len(res.Sheets))
	}
	sh := res.Sheets[0]
	if sh.Name != "Ledger" || !sh.Truncated {
		t.Fatalf("unexpected sheet metadata: %+v", sh)
	}
	if len(sh.Headers) != 2 || sh.Headers[0] != "Ma SP" || sh.Headers[1] != "So luong" {
		t.Fatalf("unexpected headers (rPh must be excluded): %#v", sh.Headers)
	}
	if len(sh.Rows) != maxSheetRows || sh.TotalRows != totalDataRows {
		t.Fatalf("got len(Rows)=%d TotalRows=%d, want %d and %d", len(sh.Rows), sh.TotalRows, maxSheetRows, totalDataRows)
	}
	if sh.Rows[0][0] != "Hang hoa" || sh.Rows[0][1] != "10" {
		t.Fatalf("unexpected first data row: %#v", sh.Rows[0])
	}
}

func TestExtractCFBMalformedHeaderBounded(t *testing.T) {
	t.Parallel()

	// Craft a minimal OLE2 header with huge numDIFATSects to ensure openCFB bounds allocations safely.
	hdr := make([]byte, 512)
	copy(hdr[0:8], ole2Magic)
	binary.LittleEndian.PutUint16(hdr[30:32], 9)          // 512-byte sectors
	binary.LittleEndian.PutUint16(hdr[32:34], 6)          // 64-byte mini sectors
	binary.LittleEndian.PutUint32(hdr[48:52], 0)          // firstDirSect
	binary.LittleEndian.PutUint32(hdr[68:72], 0)          // firstDIFATSect
	binary.LittleEndian.PutUint32(hdr[72:76], 0xFFFFFFFF) // huge numDIFATSects
	for i := range 109 {
		binary.LittleEndian.PutUint32(hdr[76+i*4:], cfbFreeSect)
	}

	if _, err := Extract("corrupt.doc", "application/msword", hdr); err == nil {
		t.Fatal("expected error for truncated malformed .doc header, got nil")
	}
}
