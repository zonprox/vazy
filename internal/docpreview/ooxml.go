package docpreview

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

func extractDOCX(data []byte) (Result, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Result{}, fmt.Errorf("invalid docx archive: %w", err)
	}
	if len(zr.File) > maxOOXMLZipEntries {
		return Result{}, errors.New("docx archive exceeds maximum entry count")
	}
	entries := indexZipEntries(zr)
	docFile, ok := entries["word/document.xml"]
	if !ok {
		return Result{}, errors.New("docx missing word/document.xml")
	}
	budget := newZipBudget()
	rc, err := openZipFileLimited(docFile, budget)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = rc.Close() }()

	blocks, truncated, err := parseWordDocumentXML(rc)
	if err != nil {
		return Result{}, err
	}

	return Result{
		Kind:      KindDocument,
		Truncated: truncated,
		Pages: []PagePreview{{
			Index:  1,
			Blocks: blocks,
		}},
	}, nil
}

func parseWordDocumentXML(r io.Reader) ([]DocumentBlock, bool, error) {
	dec := xml.NewDecoder(r)
	var blocks []DocumentBlock
	totalChars := 0
	truncated := false

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if errors.Is(err, errZipDecompressionCap) && len(blocks) > 0 {
				return blocks, true, nil
			}
			return nil, false, fmt.Errorf("parse docx xml: %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "p":
			blk, err := decodeWordParagraph(dec)
			if err != nil {
				return nil, false, err
			}
			if strings.TrimSpace(blk.Text) == "" {
				continue
			}
			totalChars += len(blk.Text)
			if totalChars > maxTextBytes {
				truncated = true
				return blocks, truncated, nil
			}
			blocks = append(blocks, blk)
		case "tbl":
			blk, err := decodeWordTable(dec)
			if err != nil {
				return nil, false, err
			}
			if len(blk.Rows) == 0 {
				continue
			}
			for _, row := range blk.Rows {
				for _, c := range row {
					totalChars += len(c)
				}
			}
			if totalChars > maxTextBytes {
				truncated = true
				return blocks, truncated, nil
			}
			blocks = append(blocks, blk)
		}
	}
	return blocks, truncated, nil
}

func decodeWordParagraph(dec *xml.Decoder) (DocumentBlock, error) {
	var b strings.Builder
	headingLevel := 0
	isListItem := false
	depth := 1

	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return DocumentBlock{}, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			switch t.Name.Local {
			case "pStyle":
				for _, attr := range t.Attr {
					if attr.Name.Local == "val" {
						if lvl := parseHeadingLevel(attr.Value); lvl > 0 {
							headingLevel = lvl
						}
					}
				}
			case "numPr":
				isListItem = true
			case "tab":
				b.WriteByte('\t')
			case "br", "cr":
				b.WriteByte('\n')
			case "t":
				var txt string
				if err := dec.DecodeElement(&txt, &t); err != nil {
					return DocumentBlock{}, err
				}
				b.WriteString(txt)
				depth--
			}
		case xml.EndElement:
			depth--
		}
	}

	text := strings.TrimSpace(sanitizePreviewText(b.String()))
	blkType := blockParagraph
	if headingLevel > 0 {
		blkType = blockHeading
	} else if isListItem {
		blkType = blockListItem
	}
	return DocumentBlock{
		Type:  blkType,
		Level: headingLevel,
		Text:  text,
	}, nil
}

func decodeWordTable(dec *xml.Decoder) (DocumentBlock, error) {
	var rows [][]string
	depth := 1

	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return DocumentBlock{}, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if t.Name.Local == "tr" {
				row, err := decodeWordTableRow(dec)
				if err != nil {
					return DocumentBlock{}, err
				}
				depth--
				if len(row) > 0 && len(rows) < maxSheetRows {
					rows = append(rows, row)
				}
			}
		case xml.EndElement:
			depth--
		}
	}
	return DocumentBlock{
		Type: blockTable,
		Rows: rows,
	}, nil
}

func decodeWordTableRow(dec *xml.Decoder) ([]string, error) {
	var cells []string
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if t.Name.Local == "tc" {
				cellText, err := decodeWordTableCell(dec)
				if err != nil {
					return nil, err
				}
				depth--
				if len(cells) < maxSheetCols {
					cells = append(cells, cellText)
				}
			}
		case xml.EndElement:
			depth--
		}
	}
	return cells, nil
}

func decodeWordTableCell(dec *xml.Decoder) (string, error) {
	var parts []string
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if t.Name.Local == "p" {
				p, err := decodeWordParagraph(dec)
				if err != nil {
					return "", err
				}
				depth--
				if p.Text != "" {
					parts = append(parts, p.Text)
				}
			}
		case xml.EndElement:
			depth--
		}
	}
	return sanitizeCell(strings.Join(parts, "\n")), nil
}

func parseHeadingLevel(styleVal string) int {
	low := strings.ToLower(strings.TrimSpace(styleVal))
	if low == "title" {
		return 1
	}
	if low == "subtitle" {
		return 2
	}
	for _, prefix := range []string{blockHeading, "tocheading"} {
		if rest, ok := strings.CutPrefix(low, prefix); ok {
			if lvl, err := strconv.Atoi(strings.TrimSpace(rest)); err == nil && lvl >= 1 && lvl <= 6 {
				return lvl
			}
		}
	}
	return 0
}

func extractPPTX(data []byte) (Result, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Result{}, fmt.Errorf("invalid pptx archive: %w", err)
	}
	if len(zr.File) > maxOOXMLZipEntries {
		return Result{}, errors.New("pptx archive exceeds maximum entry count")
	}
	entries := indexZipEntries(zr)
	budget := newZipBudget()

	type slideEntry struct {
		num  int
		file *zip.File
	}
	var slides []slideEntry
	for p, f := range entries {
		if !strings.HasPrefix(p, "ppt/slides/slide") || !strings.HasSuffix(p, ".xml") {
			continue
		}
		numStr := strings.TrimSuffix(strings.TrimPrefix(p, "ppt/slides/slide"), ".xml")
		n, err := strconv.Atoi(numStr)
		if err != nil || n <= 0 {
			continue
		}
		slides = append(slides, slideEntry{num: n, file: f})
	}
	if len(slides) == 0 {
		return Result{}, errors.New("pptx contains no slides")
	}
	slices.SortFunc(slides, func(a, b slideEntry) int { return a.num - b.num })

	truncated := false
	if len(slides) > maxPages {
		slides = slides[:maxPages]
		truncated = true
	}

	pages := make([]PagePreview, 0, len(slides))
	totalChars := 0
	for _, sl := range slides {
		rc, err := openZipFileLimited(sl.file, budget)
		if err != nil {
			continue
		}
		blocks := parsePPTXSlideXML(rc)
		_ = rc.Close()
		for _, blk := range blocks {
			totalChars += len(blk.Text)
		}
		pages = append(pages, PagePreview{
			Index:  sl.num,
			Label:  fmt.Sprintf("Slide %d", sl.num),
			Blocks: blocks,
		})
		if totalChars > maxTextBytes {
			truncated = true
			break
		}
	}

	return Result{
		Kind:      KindDocument,
		Truncated: truncated,
		Pages:     pages,
	}, nil
}

func parsePPTXSlideXML(r io.Reader) []DocumentBlock {
	dec := xml.NewDecoder(r)
	var blocks []DocumentBlock
	var curPara strings.Builder
	inPara := false

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p":
				curPara.Reset()
				inPara = true
			case "t":
				if inPara {
					var txt string
					if dec.DecodeElement(&txt, &t) == nil {
						curPara.WriteString(txt)
					}
				}
			case "br":
				if inPara {
					curPara.WriteByte('\n')
				}
			}
		case xml.EndElement:
			if t.Name.Local == "p" && inPara {
				inPara = false
				clean := strings.TrimSpace(sanitizePreviewText(curPara.String()))
				if clean != "" {
					blkType := blockParagraph
					lvl := 0
					if len(blocks) == 0 && len(clean) < 120 {
						blkType = blockHeading
						lvl = 2
					}
					blocks = append(blocks, DocumentBlock{
						Type:  blkType,
						Level: lvl,
						Text:  clean,
					})
				}
			}
		}
	}
	return blocks
}
