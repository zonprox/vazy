package docpreview

import (
	"encoding/csv"
	"io"
	"strings"
)

func extractCSV(data []byte, isTSV bool) (Result, error) {
	raw := decodeTextBytes(data)
	if strings.ContainsRune(raw, '\r') {
		raw = strings.ReplaceAll(raw, "\r\n", "\n")
		raw = strings.ReplaceAll(raw, "\r", "\n")
	}

	var delim rune
	if isTSV {
		delim = '\t'
	} else {
		delim = detectCSVDelimiter(raw)
	}

	r := csv.NewReader(strings.NewReader(raw))
	r.Comma = delim
	r.FieldsPerRecord = -1
	r.LazyQuotes = true

	var headers []string
	var rows [][]string
	totalRows := 0
	maxCols := 0
	truncated := false

	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			// Skip malformed trailing line if we already extracted valid rows.
			if totalRows > 0 {
				break
			}
			return Result{}, err
		}

		// Skip completely blank lines.
		allEmpty := true
		for _, cell := range rec {
			if strings.TrimSpace(cell) != "" {
				allEmpty = false
				break
			}
		}
		if allEmpty {
			continue
		}

		if len(rec) > maxCols {
			maxCols = len(rec)
		}
		if len(rec) > maxSheetCols {
			truncated = true
		}

		if headers != nil && len(rows) >= maxSheetRows {
			totalRows++
			truncated = true
			if totalRows >= maxXLSXCountedRows {
				break
			}
			continue
		}

		colLimit := min(len(rec), maxSheetCols)
		cleanRow := make([]string, colLimit)
		for i := range colLimit {
			cleanRow[i] = sanitizeCell(rec[i])
		}

		if headers == nil {
			headers = cleanRow
			continue
		}

		totalRows++
		rows = append(rows, cleanRow)
	}

	displayCols := min(maxCols, maxSheetCols)
	if displayCols > 0 {
		if len(headers) < displayCols {
			padded := make([]string, displayCols)
			copy(padded, headers)
			headers = padded
		}
		for i, row := range rows {
			if len(row) < displayCols {
				padded := make([]string, displayCols)
				copy(padded, row)
				rows[i] = padded
			}
		}
	}
	if rows == nil {
		rows = [][]string{}
	}

	sheetName := "CSV"
	if isTSV {
		sheetName = "TSV"
	}

	return Result{
		Kind:      KindTable,
		Truncated: truncated,
		Sheets: []SheetPreview{{
			Name:      sheetName,
			Headers:   headers,
			Rows:      rows,
			TotalRows: totalRows,
			TotalCols: maxCols,
			Truncated: truncated,
		}},
	}, nil
}

func detectCSVDelimiter(raw string) rune {
	sample, _, _ := strings.Cut(raw, "\n")
	commas := strings.Count(sample, ",")
	semis := strings.Count(sample, ";")
	tabs := strings.Count(sample, "\t")
	if tabs > commas && tabs > semis {
		return '\t'
	}
	if semis > commas {
		return ';'
	}
	return ','
}
