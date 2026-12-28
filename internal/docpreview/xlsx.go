package docpreview

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxXLSXSharedStrings     = 200_000
	maxXLSXSharedStringBytes = 16 << 20
	maxXLSXCountedRows       = 50_000
	maxXLSXColIndex          = 16_384 // Excel hard column limit (XFD)
	maxOOXMLZipEntries       = 4096
)

var errZipDecompressionCap = errors.New("archive entry exceeds decompression cap")

type zipBudget struct {
	remaining int64
}

func newZipBudget() *zipBudget {
	return &zipBudget{remaining: maxZipTotalUncompressed}
}

type limitedZipReadCloser struct {
	rc       io.ReadCloser
	entryRem int64
	budget   *zipBudget
	name     string
}

func (l *limitedZipReadCloser) Read(p []byte) (int, error) {
	allow := l.entryRem
	if l.budget != nil && l.budget.remaining < allow {
		allow = l.budget.remaining
	}
	if allow <= 0 {
		// Probe 1 byte to distinguish exact EOF from genuine cap overflow.
		var probe [1]byte
		n, err := l.rc.Read(probe[:])
		if n > 0 {
			return 0, fmt.Errorf("%w: %q", errZipDecompressionCap, l.name)
		}
		if err != nil {
			return 0, err
		}
		return 0, fmt.Errorf("%w: %q", errZipDecompressionCap, l.name)
	}
	if int64(len(p)) > allow {
		p = p[:allow]
	}
	n, err := l.rc.Read(p)
	if n > 0 {
		l.entryRem -= int64(n)
		if l.budget != nil {
			l.budget.remaining -= int64(n)
		}
	}
	return n, err
}

func (l *limitedZipReadCloser) Close() error {
	return l.rc.Close()
}

func openZipFileLimited(zf *zip.File, budget *zipBudget) (io.ReadCloser, error) {
	if zf == nil {
		return nil, errors.New("nil zip entry")
	}
	if budget != nil && budget.remaining <= 0 {
		return nil, errZipDecompressionCap
	}
	rc, err := zf.Open()
	if err != nil {
		return nil, err
	}
	return &limitedZipReadCloser{
		rc:       rc,
		entryRem: maxZipEntryUncompressed,
		budget:   budget,
		name:     zf.Name,
	}, nil
}

func readZipFileLimited(zf *zip.File, budget *zipBudget) ([]byte, error) {
	if zf == nil {
		return nil, errors.New("nil zip entry")
	}
	if zf.UncompressedSize64 > maxZipEntryUncompressed {
		return nil, fmt.Errorf("archive entry %q exceeds size limit", zf.Name)
	}
	rc, err := openZipFileLimited(zf, budget)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	return io.ReadAll(rc)
}

func indexZipEntries(zr *zip.Reader) map[string]*zip.File {
	limit := min(len(zr.File), maxOOXMLZipEntries)
	out := make(map[string]*zip.File, limit)
	for i := range limit {
		f := zr.File[i]
		norm := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(f.Name, "\\", "/")), "/")
		out[norm] = f
	}
	return out
}

func sniffOOXMLFormat(data []byte) string {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(zr.File) > maxOOXMLZipEntries {
		return ""
	}
	entries := indexZipEntries(zr)
	if _, ok := entries["word/document.xml"]; ok {
		return fmtDOCX
	}
	if _, ok := entries["xl/workbook.xml"]; ok {
		return fmtXLSX
	}
	if _, ok := entries["ppt/presentation.xml"]; ok {
		return fmtPPTX
	}
	return ""
}

type xlsxWorkbookXML struct {
	Sheets []struct {
		Name    string `xml:"name,attr"`
		SheetID string `xml:"sheetId,attr"`
		RelID   string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		RelID2  string `xml:"id,attr"`
	} `xml:"sheets>sheet"`
}

type xlsxRelsXML struct {
	Rels []struct {
		ID     string `xml:"Id,attr"`
		Target string `xml:"Target,attr"`
	} `xml:"Relationship"`
}

type xlsxStylesXML struct {
	NumFmts []struct {
		ID   int    `xml:"numFmtId,attr"`
		Code string `xml:"formatCode,attr"`
	} `xml:"numFmts>numFmt"`
	CellXfs []struct {
		NumFmtID int `xml:"numFmtId,attr"`
	} `xml:"cellXfs>xf"`
}

func extractXLSX(data []byte) (Result, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Result{}, fmt.Errorf("invalid xlsx archive: %w", err)
	}
	if len(zr.File) > maxOOXMLZipEntries {
		return Result{}, errors.New("xlsx archive exceeds maximum entry count")
	}
	entries := indexZipEntries(zr)
	budget := newZipBudget()

	// Stream shared strings table directly from the zip entry to avoid full-DOM heap spikes.
	var sharedStrings []string
	if ssf, ok := entries["xl/sharedStrings.xml"]; ok {
		sharedStrings = streamXLSXSharedStrings(ssf, budget)
	}

	// Load date style indices so Excel serial dates render human-readably.
	dateStyles := make(map[int]bool)
	if stf, ok := entries["xl/styles.xml"]; ok {
		if raw, err := readZipFileLimited(stf, budget); err == nil {
			var parsed xlsxStylesXML
			if xml.Unmarshal(raw, &parsed) == nil {
				customDateFmt := make(map[int]bool)
				for _, nf := range parsed.NumFmts {
					if looksLikeExcelDateFormat(nf.Code) {
						customDateFmt[nf.ID] = true
					}
				}
				for idx, xf := range parsed.CellXfs {
					if isBuiltinExcelDateFmt(xf.NumFmtID) || customDateFmt[xf.NumFmtID] {
						dateStyles[idx] = true
					}
				}
			}
		}
	}

	// Resolve sheet names & paths via workbook.xml + workbook.xml.rels.
	type sheetTarget struct {
		name string
		path string
	}
	var targets []sheetTarget

	relMap := make(map[string]string)
	if rf, ok := entries["xl/_rels/workbook.xml.rels"]; ok {
		if raw, err := readZipFileLimited(rf, budget); err == nil {
			var rels xlsxRelsXML
			if xml.Unmarshal(raw, &rels) == nil {
				for _, rel := range rels.Rels {
					target := strings.TrimPrefix(strings.ReplaceAll(rel.Target, "\\", "/"), "/")
					if !strings.HasPrefix(target, "xl/") {
						target = path.Clean("xl/" + target)
					}
					relMap[rel.ID] = target
				}
			}
		}
	}
	if wbf, ok := entries["xl/workbook.xml"]; ok {
		if raw, err := readZipFileLimited(wbf, budget); err == nil {
			var wb xlsxWorkbookXML
			if xml.Unmarshal(raw, &wb) == nil {
				for i, sh := range wb.Sheets {
					rid := sh.RelID
					if rid == "" {
						rid = sh.RelID2
					}
					p := relMap[rid]
					if p == "" {
						p = fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1)
					}
					if _, exists := entries[p]; exists {
						name := strings.TrimSpace(sh.Name)
						if name == "" {
							name = fmt.Sprintf("Sheet %d", i+1)
						}
						targets = append(targets, sheetTarget{name: name, path: p})
					}
				}
			}
		}
	}
	if len(targets) == 0 {
		var fallbackPaths []string
		for p := range entries {
			if strings.HasPrefix(p, "xl/worksheets/sheet") && strings.HasSuffix(p, ".xml") {
				fallbackPaths = append(fallbackPaths, p)
			}
		}
		slices.Sort(fallbackPaths)
		for i, p := range fallbackPaths {
			targets = append(targets, sheetTarget{name: fmt.Sprintf("Sheet %d", i+1), path: p})
		}
	}
	if len(targets) == 0 {
		return Result{}, errors.New("xlsx workbook contains no worksheets")
	}

	anyTruncated := false
	if len(targets) > maxSheets {
		targets = targets[:maxSheets]
		anyTruncated = true
	}

	sheets := make([]SheetPreview, 0, len(targets))
	for _, tgt := range targets {
		sh, ok := streamXLSXWorksheet(tgt.name, entries[tgt.path], budget, sharedStrings, dateStyles)
		if !ok {
			continue
		}
		if sh.Truncated {
			anyTruncated = true
		}
		sheets = append(sheets, sh)
	}
	if len(sheets) == 0 {
		return Result{}, errors.New("failed to parse any xlsx worksheet")
	}

	return Result{
		Kind:      KindTable,
		Truncated: anyTruncated,
		Sheets:    sheets,
	}, nil
}

func streamXLSXSharedStrings(zf *zip.File, budget *zipBudget) []string {
	rc, err := openZipFileLimited(zf, budget)
	if err != nil {
		return nil
	}
	defer func() { _ = rc.Close() }()

	dec := xml.NewDecoder(rc)
	var out []string
	totalBytes := 0

	for len(out) < maxXLSXSharedStrings && totalBytes < maxXLSXSharedStringBytes {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "si" {
			continue
		}
		s, err := decodeXLSXSharedStringItem(dec)
		if err != nil {
			break
		}
		totalBytes += len(s)
		out = append(out, s)
	}
	return out
}

func decodeXLSXSharedStringItem(dec *xml.Decoder) (string, error) {
	var sb strings.Builder
	depth := 1
	skipDepth := 0

	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if skipDepth > 0 {
				continue
			}
			// Ignore phonetic ruby guides (<rPh>) inside shared strings.
			if t.Name.Local == "rPh" {
				skipDepth = depth
				continue
			}
			if t.Name.Local == "t" {
				var txt string
				if err := dec.DecodeElement(&txt, &t); err != nil {
					return "", err
				}
				sb.WriteString(txt)
				depth--
			}
		case xml.EndElement:
			if skipDepth == depth {
				skipDepth = 0
			}
			depth--
		}
	}
	return sb.String(), nil
}

func streamXLSXWorksheet(
	name string,
	zf *zip.File,
	budget *zipBudget,
	sharedStrings []string,
	dateStyles map[int]bool,
) (SheetPreview, bool) {
	rc, err := openZipFileLimited(zf, budget)
	if err != nil {
		return SheetPreview{}, false
	}
	defer func() { _ = rc.Close() }()

	dec := xml.NewDecoder(rc)
	var rawRows [][]string
	maxCols := 0
	totalNonEmpty := 0
	truncated := false
	parsedAnyToken := false

	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			if errors.Is(err, errZipDecompressionCap) && len(rawRows) > 0 {
				truncated = true
				break
			}
			if len(rawRows) > 0 {
				truncated = true
				break
			}
			return SheetPreview{}, false
		}
		parsedAnyToken = true
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "row" {
			continue
		}

		// Once we have collected header + maxSheetRows data rows, avoid cell allocations
		// and only do a bounded lightweight count of remaining non-empty rows.
		if len(rawRows) > maxSheetRows {
			if totalNonEmpty >= maxXLSXCountedRows {
				truncated = true
				break
			}
			hasVal, rowErr := skipAndCheckXLSXRowNonEmpty(dec)
			if rowErr != nil {
				truncated = true
				break
			}
			if hasVal {
				totalNonEmpty++
				truncated = true
			}
			continue
		}

		rowCells, rowMaxCol, hasVal, colTrunc, rowErr := decodeXLSXRow(dec, sharedStrings, dateStyles)
		if rowErr != nil {
			if len(rawRows) > 0 {
				truncated = true
				break
			}
			return SheetPreview{}, false
		}
		if colTrunc {
			truncated = true
		}
		if !hasVal {
			continue
		}
		if rowMaxCol+1 > maxCols {
			maxCols = rowMaxCol + 1
		}
		totalNonEmpty++
		displayCols := max(min(rowMaxCol+1, maxSheetCols), 0)
		line := make([]string, displayCols)
		for ci, v := range rowCells {
			if ci >= 0 && ci < displayCols {
				line[ci] = v
			}
		}
		rawRows = append(rawRows, line)
	}

	if !parsedAnyToken {
		return SheetPreview{}, false
	}

	displayCols := min(maxCols, maxSheetCols)
	var headers []string
	var rows [][]string
	totalDataRows := 0

	if len(rawRows) > 0 {
		headers = padStringSlice(rawRows[0], displayCols)
		if len(rawRows) > 1 {
			rows = make([][]string, 0, len(rawRows)-1)
			for _, r := range rawRows[1:] {
				rows = append(rows, padStringSlice(r, displayCols))
			}
		}
		totalDataRows = max(totalNonEmpty-1, 0)
	}
	if rows == nil {
		rows = [][]string{}
	}

	return SheetPreview{
		Name:      name,
		Headers:   headers,
		Rows:      rows,
		TotalRows: totalDataRows,
		TotalCols: maxCols,
		Truncated: truncated,
	}, true
}

func decodeXLSXRow(
	dec *xml.Decoder,
	sharedStrings []string,
	dateStyles map[int]bool,
) (map[int]string, int, bool, bool, error) {
	rowCells := make(map[int]string)
	rowMaxCol := -1
	hasVal := false
	colTruncated := false
	autoCol := 0
	depth := 1

	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return nil, -1, false, false, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if t.Name.Local != "c" {
				continue
			}
			var (
				ref      string
				cellType string
				styleIdx int
			)
			for _, attr := range t.Attr {
				switch attr.Name.Local {
				case "r":
					ref = attr.Value
				case "t":
					cellType = attr.Value
				case "s":
					if parsed, convErr := strconv.Atoi(attr.Value); convErr == nil {
						styleIdx = parsed
					}
				}
			}
			colIdx := parseXLSXColIndex(ref)
			if colIdx < 0 {
				colIdx = autoCol
			}
			if colIdx < maxXLSXColIndex {
				autoCol = colIdx + 1
			} else {
				autoCol = maxXLSXColIndex
			}
			if colIdx > rowMaxCol {
				rowMaxCol = colIdx
			}

			val, inlineStr, cellErr := decodeXLSXCellBody(dec)
			if cellErr != nil {
				return nil, -1, false, false, cellErr
			}
			depth-- // decodeXLSXCellBody consumed </c>

			decoded := decodeXLSXCellValue(cellType, styleIdx, val, inlineStr, sharedStrings, dateStyles)
			if decoded != "" {
				hasVal = true
			}
			if colIdx >= 0 && colIdx < maxSheetCols {
				rowCells[colIdx] = decoded
			} else {
				colTruncated = true
			}
		case xml.EndElement:
			depth--
		}
	}
	return rowCells, rowMaxCol, hasVal, colTruncated, nil
}

func decodeXLSXCellBody(dec *xml.Decoder) (val, inlineStr string, err error) {
	var inlineBuf strings.Builder
	depth := 1
	inIS := false

	for depth > 0 {
		tok, tokErr := dec.Token()
		if tokErr != nil {
			return "", "", tokErr
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			switch t.Name.Local {
			case "v":
				var v string
				if decErr := dec.DecodeElement(&v, &t); decErr != nil {
					return "", "", decErr
				}
				val = v
				depth--
			case "is":
				inIS = true
			case "t":
				if inIS {
					var txt string
					if decErr := dec.DecodeElement(&txt, &t); decErr != nil {
						return "", "", decErr
					}
					inlineBuf.WriteString(txt)
					depth--
				}
			}
		case xml.EndElement:
			if t.Name.Local == "is" {
				inIS = false
			}
			depth--
		}
	}
	return val, inlineBuf.String(), nil
}

func skipAndCheckXLSXRowNonEmpty(dec *xml.Decoder) (bool, error) {
	depth := 1
	hasVal := false
	inVal := false

	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return false, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if t.Name.Local == "v" || t.Name.Local == "t" {
				inVal = true
			}
		case xml.CharData:
			if inVal && !hasVal && len(bytes.TrimSpace(t)) > 0 {
				hasVal = true
			}
		case xml.EndElement:
			if t.Name.Local == "v" || t.Name.Local == "t" {
				inVal = false
			}
			depth--
		}
	}
	return hasVal, nil
}

func decodeXLSXCellValue(
	cellType string,
	styleIdx int,
	val, inlineStr string,
	sharedStrings []string,
	dateStyles map[int]bool,
) string {
	switch cellType {
	case "s":
		idx, err := strconv.Atoi(strings.TrimSpace(val))
		if err == nil && idx >= 0 && idx < len(sharedStrings) {
			return sanitizeCell(sharedStrings[idx])
		}
		return ""
	case "inlineStr":
		return sanitizeCell(inlineStr)
	case "b":
		if strings.TrimSpace(val) == "1" {
			return "TRUE"
		}
		return "FALSE"
	case "str", "e":
		return sanitizeCell(val)
	default:
		trimmed := strings.TrimSpace(val)
		if trimmed == "" {
			return ""
		}
		if dateStyles[styleIdx] {
			if f, err := strconv.ParseFloat(trimmed, 64); err == nil && f > 0 && f < 2958466 {
				return formatExcelSerialDate(f)
			}
		}
		return sanitizeCell(trimmed)
	}
}

func parseXLSXColIndex(ref string) int {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return -1
	}
	col := 0
	letters := 0
	for i := range len(ref) {
		ch := ref[i]
		switch {
		case ch >= 'A' && ch <= 'Z':
			letters++
			if letters > 4 {
				return maxXLSXColIndex
			}
			col = col*26 + int(ch-'A'+1)
		case ch >= 'a' && ch <= 'z':
			letters++
			if letters > 4 {
				return maxXLSXColIndex
			}
			col = col*26 + int(ch-'a'+1)
		default:
			if letters == 0 {
				return -1
			}
			return min(col-1, maxXLSXColIndex)
		}
		if col > maxXLSXColIndex {
			return maxXLSXColIndex
		}
	}
	if letters == 0 {
		return -1
	}
	return min(col-1, maxXLSXColIndex)
}

func isBuiltinExcelDateFmt(id int) bool {
	return (id >= 14 && id <= 22) || (id >= 45 && id <= 47)
}

func looksLikeExcelDateFormat(code string) bool {
	low := strings.ToLower(code)
	return (strings.Contains(low, "yy") && strings.Contains(low, "mm")) ||
		(strings.Contains(low, "dd") && strings.Contains(low, "mm"))
}

func formatExcelSerialDate(serial float64) string {
	// Excel 1900 date system (accounting for the intentional 1900 leap-year bug).
	days := int(math.Floor(serial))
	frac := serial - float64(days)
	base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	t := base.AddDate(0, 0, days)
	if frac > 1e-6 {
		secs := int(math.Round(frac * 86400))
		t = t.Add(time.Duration(secs) * time.Second)
		return t.Format("2006-01-02 15:04")
	}
	return t.Format("2006-01-02")
}

func padStringSlice(in []string, size int) []string {
	if len(in) >= size {
		return in[:size]
	}
	out := make([]string, size)
	copy(out, in)
	return out
}
