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

type zipBudget struct {
	remaining int64
}

func newZipBudget() *zipBudget {
	return &zipBudget{remaining: maxZipTotalUncompressed}
}

func readZipFileLimited(zf *zip.File, budget *zipBudget) ([]byte, error) {
	if zf == nil {
		return nil, errors.New("nil zip entry")
	}
	if zf.UncompressedSize64 > maxZipEntryUncompressed {
		return nil, fmt.Errorf("archive entry %q exceeds size limit", zf.Name)
	}
	rc, err := zf.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()

	capBytes := int64(maxZipEntryUncompressed)
	if budget != nil && budget.remaining < capBytes {
		capBytes = budget.remaining
	}
	if capBytes <= 0 {
		return nil, errors.New("archive total decompressed size limit exceeded")
	}
	data, err := io.ReadAll(io.LimitReader(rc, capBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > capBytes {
		return nil, fmt.Errorf("archive entry %q exceeds decompression cap", zf.Name)
	}
	if budget != nil {
		budget.remaining -= int64(len(data))
	}
	return data, nil
}

func indexZipEntries(zr *zip.Reader) map[string]*zip.File {
	out := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		norm := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(f.Name, "\\", "/")), "/")
		out[norm] = f
	}
	return out
}

func sniffOOXMLFormat(data []byte) string {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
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

type xlsxSharedStringsXML struct {
	Items []struct {
		T string `xml:"t"`
		R []struct {
			T string `xml:"t"`
		} `xml:"r"`
	} `xml:"si"`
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

type xlsxWorksheetXML struct {
	Rows []struct {
		R     int `xml:"r,attr"`
		Cells []struct {
			Ref   string `xml:"r,attr"`
			Type  string `xml:"t,attr"`
			Style int    `xml:"s,attr"`
			Val   string `xml:"v"`
			IS    struct {
				T string `xml:"t"`
				R []struct {
					T string `xml:"t"`
				} `xml:"r"`
			} `xml:"is"`
		} `xml:"c"`
	} `xml:"sheetData>row"`
}

func extractXLSX(data []byte) (Result, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Result{}, fmt.Errorf("invalid xlsx archive: %w", err)
	}
	entries := indexZipEntries(zr)
	budget := newZipBudget()

	// Load shared strings table if present.
	var sharedStrings []string
	if ssf, ok := entries["xl/sharedStrings.xml"]; ok {
		if raw, err := readZipFileLimited(ssf, budget); err == nil {
			var parsed xlsxSharedStringsXML
			if xml.Unmarshal(raw, &parsed) == nil {
				sharedStrings = make([]string, len(parsed.Items))
				for i, si := range parsed.Items {
					if len(si.R) > 0 {
						var sb strings.Builder
						for _, run := range si.R {
							sb.WriteString(run.T)
						}
						sharedStrings[i] = sb.String()
					} else {
						sharedStrings[i] = si.T
					}
				}
			}
		}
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
		raw, err := readZipFileLimited(entries[tgt.path], budget)
		if err != nil {
			continue
		}
		var ws xlsxWorksheetXML
		if err := xml.Unmarshal(raw, &ws); err != nil {
			continue
		}

		sh := buildXLSXSheetPreview(tgt.name, ws, sharedStrings, dateStyles)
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

func buildXLSXSheetPreview(name string, ws xlsxWorksheetXML, sharedStrings []string, dateStyles map[int]bool) SheetPreview {
	var rawRows [][]string
	maxCols := 0
	totalNonEmpty := 0
	truncated := false

	for _, row := range ws.Rows {
		if len(row.Cells) == 0 {
			continue
		}
		rowCells := make(map[int]string, len(row.Cells))
		rowMaxCol := -1
		hasVal := false
		autoCol := 0

		for _, c := range row.Cells {
			colIdx := parseXLSXColIndex(c.Ref)
			if colIdx < 0 {
				colIdx = autoCol
			}
			autoCol = colIdx + 1

			val := decodeXLSXCellValue(c.Type, c.Style, c.Val, c.IS.T, c.IS.R, sharedStrings, dateStyles)
			if val != "" {
				hasVal = true
			}
			if colIdx > rowMaxCol {
				rowMaxCol = colIdx
			}
			if colIdx < maxSheetCols {
				rowCells[colIdx] = val
			} else {
				truncated = true
			}
		}
		if !hasVal {
			continue
		}
		if rowMaxCol+1 > maxCols {
			maxCols = rowMaxCol + 1
		}
		totalNonEmpty++
		if len(rawRows) <= maxSheetRows { // +1 because first row becomes header
			displayCols := min(rowMaxCol+1, maxSheetCols)
			line := make([]string, displayCols)
			for ci, v := range rowCells {
				if ci < displayCols {
					line[ci] = v
				}
			}
			rawRows = append(rawRows, line)
		} else {
			truncated = true
		}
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
	}
}

func decodeXLSXCellValue(cellType string, styleIdx int, val, inlineT string, inlineRuns []struct {
	T string `xml:"t"`
}, sharedStrings []string, dateStyles map[int]bool) string {
	switch cellType {
	case "s":
		idx, err := strconv.Atoi(strings.TrimSpace(val))
		if err == nil && idx >= 0 && idx < len(sharedStrings) {
			return sanitizeCell(sharedStrings[idx])
		}
		return ""
	case "inlineStr":
		if len(inlineRuns) > 0 {
			var sb strings.Builder
			for _, r := range inlineRuns {
				sb.WriteString(r.T)
			}
			return sanitizeCell(sb.String())
		}
		return sanitizeCell(inlineT)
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
	seen := false
	for i := range len(ref) {
		ch := ref[i]
		switch {
		case ch >= 'A' && ch <= 'Z':
			col = col*26 + int(ch-'A'+1)
			seen = true
		case ch >= 'a' && ch <= 'z':
			col = col*26 + int(ch-'a'+1)
			seen = true
		default:
			if !seen {
				return -1
			}
			return col - 1
		}
	}
	if !seen {
		return -1
	}
	return col - 1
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
