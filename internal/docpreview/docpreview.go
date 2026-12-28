// Package docpreview extracts safe, bounded, structured previews (tables, pages, blocks,
// and plain text) from popular document formats (PDF, DOCX, DOC, XLSX, XLS, CSV, TSV,
// PPTX, TXT, MD, JSON, XML, YAML, and source files) using pure Go (CGO_ENABLED=0).
package docpreview

import (
	"bytes"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	// MaxInputBytes caps the maximum raw document payload accepted for preview extraction.
	MaxInputBytes = 15 << 20 // 15 MiB

	maxZipEntryUncompressed = 16 << 20 // 16 MiB per archive entry (zip-bomb guard)
	maxZipTotalUncompressed = 32 << 20 // 32 MiB total decompressed per document
	maxSheetRows            = 500
	maxSheetCols            = 50
	maxSheets               = 25
	maxPages                = 100
	maxTextBytes            = 256 << 10 // 256 KiB plain text preview cap
	maxCellRunes            = 500
)

var (
	// ErrUnsupportedFormat is returned when a file extension / MIME / magic header is not previewable.
	ErrUnsupportedFormat = errors.New("unsupported document format for preview")
	// ErrDocumentTooLarge is returned when input exceeds MaxInputBytes.
	ErrDocumentTooLarge = errors.New("document exceeds preview size limit")
)

// Kind identifies how the frontend should render a structured preview.
type Kind string

const (
	KindTable    Kind = "table"
	KindDocument Kind = "document"
	KindText     Kind = "text"

	fmtPDF  = "pdf"
	fmtDOCX = "docx"
	fmtDOC  = "doc"
	fmtXLSX = "xlsx"
	fmtXLS  = "xls"
	fmtCSV  = "csv"
	fmtTSV  = "tsv"
	fmtPPTX = "pptx"
	fmtTXT  = "txt"
	fmtMD   = "md"
	fmtJSON = "json"
	fmtYAML = "yaml"
	fmtXML  = "xml"
	fmtHTML = "html"

	langText     = string(KindText)
	langMarkdown = "markdown"
	langBash     = "bash"

	blockHeading   = "heading"
	blockParagraph = "paragraph"
	blockListItem  = "list_item"
	blockTable     = "table"
)

// Result is the structured JSON-serializable preview payload returned by Extract.
type Result struct {
	FileName  string         `json:"file_name"`
	Format    string         `json:"format"`
	Kind      Kind           `json:"kind"`
	ByteSize  int            `json:"byte_size"`
	Truncated bool           `json:"truncated,omitempty"`
	Notice    string         `json:"notice,omitempty"`
	Sheets    []SheetPreview `json:"sheets,omitempty"`
	Pages     []PagePreview  `json:"pages,omitempty"`
	Text      string         `json:"text,omitempty"`
	Language  string         `json:"language,omitempty"`
	LineCount int            `json:"line_count,omitempty"`
}

// SheetPreview represents one spreadsheet tab or CSV/TSV table.
type SheetPreview struct {
	Name      string     `json:"name"`
	Headers   []string   `json:"headers,omitempty"`
	Rows      [][]string `json:"rows"`
	TotalRows int        `json:"total_rows"`
	TotalCols int        `json:"total_cols"`
	Truncated bool       `json:"truncated,omitempty"`
}

// DocumentBlock represents a semantic block inside a document page/section.
type DocumentBlock struct {
	Type  string     `json:"type"`            // "heading" | "paragraph" | "list_item" | "table"
	Level int        `json:"level,omitempty"` // 1..6 for headings
	Text  string     `json:"text,omitempty"`
	Rows  [][]string `json:"rows,omitempty"`
}

// PagePreview represents a page (PDF), slide (PPTX), or logical section (DOCX/DOC).
type PagePreview struct {
	Index  int             `json:"index"`
	Label  string          `json:"label,omitempty"`
	Blocks []DocumentBlock `json:"blocks,omitempty"`
	Text   string          `json:"text,omitempty"`
}

var textExtensionLanguage = map[string]string{
	fmtTXT:       langText,
	"log":        langText,
	fmtMD:        langMarkdown,
	langMarkdown: langMarkdown,
	fmtJSON:      fmtJSON,
	"jsonl":      fmtJSON,
	fmtYAML:      fmtYAML,
	"yml":        fmtYAML,
	fmtXML:       fmtXML,
	"svg":        fmtXML,
	fmtHTML:      fmtHTML,
	"htm":        fmtHTML,
	"css":        "css",
	"sql":        "sql",
	"go":         "go",
	"ts":         "typescript",
	"tsx":        "tsx",
	"js":         "javascript",
	"jsx":        "javascript",
	"py":         "python",
	"sh":         langBash,
	langBash:     langBash,
	"env":        langText,
	"ini":        "ini",
	"toml":       "toml",
	"conf":       langText,
}

// IsSupported reports whether the filename or MIME type can be previewed.
func IsSupported(fileName, mimeType string) bool {
	return DetectFormat(fileName, mimeType, nil) != ""
}

// DetectFormat identifies the canonical document format from extension, MIME, and optional magic bytes.
func DetectFormat(fileName, mimeType string, data []byte) string {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(strings.TrimSpace(fileName))), ".")
	lowMIME := strings.ToLower(strings.TrimSpace(mimeType))
	if idx := strings.IndexByte(lowMIME, ';'); idx >= 0 {
		lowMIME = strings.TrimSpace(lowMIME[:idx])
	}

	switch ext {
	case fmtPDF, fmtDOCX, fmtDOC, fmtXLSX, fmtXLS, fmtCSV, fmtTSV, fmtPPTX:
		return ext
	}
	if _, ok := textExtensionLanguage[ext]; ok {
		return ext
	}

	switch lowMIME {
	case "application/pdf":
		return fmtPDF
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return fmtDOCX
	case "application/msword":
		return fmtDOC
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return fmtXLSX
	case "application/vnd.ms-excel":
		return fmtXLS
	case "application/vnd.openxmlformats-officedocument.presentationml.presentation":
		return fmtPPTX
	case "text/csv", "application/csv":
		return fmtCSV
	case "text/tab-separated-values":
		return fmtTSV
	case "application/json":
		return fmtJSON
	case "application/xml", "text/xml":
		return fmtXML
	case "text/markdown":
		return fmtMD
	case "text/plain":
		return fmtTXT
	}
	if strings.HasPrefix(lowMIME, "text/") {
		return fmtTXT
	}

	// Sniff magic bytes as fallback when filename/MIME are absent or generic.
	if len(data) >= 4 {
		if bytes.HasPrefix(data, []byte("%PDF")) {
			return fmtPDF
		}
		if bytes.HasPrefix(data, ole2Magic) {
			return sniffOLE2Format(data)
		}
		if bytes.HasPrefix(data, []byte("PK\x03\x04")) {
			return sniffOOXMLFormat(data)
		}
	}
	return ""
}

// Extract parses raw document bytes into a bounded, safe structured preview Result.
func Extract(fileName, mimeType string, data []byte) (Result, error) {
	if len(data) == 0 {
		return Result{}, errors.New("empty document payload")
	}
	if len(data) > MaxInputBytes {
		return Result{}, fmt.Errorf("%w: %d bytes", ErrDocumentTooLarge, len(data))
	}

	format := DetectFormat(fileName, mimeType, data)
	if format == "" {
		return Result{}, ErrUnsupportedFormat
	}

	cleanName := strings.TrimSpace(fileName)
	if cleanName == "" {
		cleanName = "document." + format
	}

	var res Result
	var err error
	switch format {
	case fmtCSV:
		res, err = extractCSV(data, false)
	case fmtTSV:
		res, err = extractCSV(data, true)
	case fmtXLSX:
		res, err = extractXLSX(data)
	case fmtXLS:
		res, err = extractXLS(data)
	case fmtDOCX:
		res, err = extractDOCX(data)
	case fmtDOC:
		res, err = extractDOC(data)
	case fmtPPTX:
		res, err = extractPPTX(data)
	case fmtPDF:
		res, err = extractPDF(data)
	default:
		lang := textExtensionLanguage[format]
		if lang == "" {
			lang = langText
		}
		res = extractPlainTextFile(data, format, lang)
	}
	if err != nil {
		return Result{}, err
	}
	res.FileName = cleanName
	res.Format = format
	res.ByteSize = len(data)
	return res, nil
}

// ExtractPlainText extracts a concise, bounded plain-text summary suitable for AI context or KB indexing.
func ExtractPlainText(fileName, mimeType string, data []byte, maxRunes int) (string, bool) {
	if maxRunes <= 0 {
		maxRunes = 16_000
	}
	res, err := Extract(fileName, mimeType, data)
	if err != nil {
		return "", false
	}

	var b strings.Builder
	switch res.Kind {
	case KindText:
		b.WriteString(res.Text)
	case KindTable:
		for i, sh := range res.Sheets {
			if i > 0 {
				b.WriteString("\n\n")
			}
			if sh.Name != "" {
				b.WriteString("## " + sh.Name + "\n")
			}
			if len(sh.Headers) > 0 {
				b.WriteString(strings.Join(sh.Headers, " | ") + "\n")
			}
			for _, row := range sh.Rows {
				b.WriteString(strings.Join(row, " | ") + "\n")
				if b.Len() > maxRunes*4 {
					break
				}
			}
		}
	case KindDocument:
		for i, p := range res.Pages {
			if i > 0 {
				b.WriteString("\n\n")
			}
			if p.Label != "" {
				b.WriteString("--- " + p.Label + " ---\n")
			}
			if len(p.Blocks) > 0 {
				for _, blk := range p.Blocks {
					switch blk.Type {
					case blockTable:
						for _, row := range blk.Rows {
							b.WriteString(strings.Join(row, " | ") + "\n")
						}
					default:
						if strings.TrimSpace(blk.Text) != "" {
							b.WriteString(blk.Text + "\n")
						}
					}
					if b.Len() > maxRunes*4 {
						break
					}
				}
			} else if strings.TrimSpace(p.Text) != "" {
				b.WriteString(p.Text)
			}
		}
	}

	out := strings.TrimSpace(b.String())
	if out == "" {
		return "", false
	}
	return truncateRunes(out, maxRunes), true
}

func extractPlainTextFile(data []byte, format, lang string) Result {
	decoded := decodeTextBytes(data)
	truncated := false
	if len(decoded) > maxTextBytes {
		decoded = truncateBytesValidUTF8(decoded, maxTextBytes)
		truncated = true
	}

	if format == fmtJSON && !truncated && len(decoded) <= 128<<10 {
		var anyVal any
		if err := json.Unmarshal([]byte(decoded), &anyVal); err == nil {
			var indented bytes.Buffer
			if indentJSONValue(&indented, anyVal, maxTextBytes, 64) == nil && indented.Len() <= maxTextBytes {
				decoded = indented.String()
			}
		}
	}

	decoded = sanitizePreviewText(decoded)
	lineCount := 0
	if decoded != "" {
		lineCount = strings.Count(decoded, "\n") + 1
	}

	return Result{
		Kind:      KindText,
		Text:      decoded,
		Language:  lang,
		LineCount: lineCount,
		Truncated: truncated,
	}
}

var errJSONIndentCap = errors.New("json indentation exceeds preview cap")

func indentJSONValue(dst *bytes.Buffer, parsed any, maxBytes, maxDepth int) error {
	return writeIndentedJSON(dst, parsed, 0, maxBytes, maxDepth)
}

func writeIndentedJSON(dst *bytes.Buffer, v any, depth, maxBytes, maxDepth int) error {
	if depth > maxDepth || dst.Len() > maxBytes {
		return errJSONIndentCap
	}
	indent := strings.Repeat("  ", depth)
	nextIndent := strings.Repeat("  ", depth+1)
	switch val := v.(type) {
	case map[string]any:
		if len(val) == 0 {
			dst.WriteString("{}")
			return nil
		}
		dst.WriteString("{\n")
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for i, k := range keys {
			dst.WriteString(nextIndent)
			kb, _ := json.Marshal(k)
			dst.Write(kb)
			dst.WriteString(": ")
			if err := writeIndentedJSON(dst, val[k], depth+1, maxBytes, maxDepth); err != nil {
				return err
			}
			if i+1 < len(keys) {
				dst.WriteByte(',')
			}
			dst.WriteByte('\n')
			if dst.Len() > maxBytes {
				return errJSONIndentCap
			}
		}
		dst.WriteString(indent)
		dst.WriteByte('}')
	case []any:
		if len(val) == 0 {
			dst.WriteString("[]")
			return nil
		}
		dst.WriteString("[\n")
		for i, item := range val {
			dst.WriteString(nextIndent)
			if err := writeIndentedJSON(dst, item, depth+1, maxBytes, maxDepth); err != nil {
				return err
			}
			if i+1 < len(val) {
				dst.WriteByte(',')
			}
			dst.WriteByte('\n')
			if dst.Len() > maxBytes {
				return errJSONIndentCap
			}
		}
		dst.WriteString(indent)
		dst.WriteByte(']')
	default:
		b, _ := json.Marshal(val)
		dst.Write(b)
	}
	if dst.Len() > maxBytes {
		return errJSONIndentCap
	}
	return nil
}

func decodeTextBytes(data []byte) string {
	// UTF-8 BOM
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		return string(data[3:])
	}
	// UTF-16LE BOM
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE {
		return decodeUTF16(data[2:], binary.LittleEndian)
	}
	// UTF-16BE BOM
	if len(data) >= 2 && data[0] == 0xFE && data[1] == 0xFF {
		return decodeUTF16(data[2:], binary.BigEndian)
	}
	if utf8.Valid(data) {
		return string(data)
	}
	return strings.ToValidUTF8(string(data), "\uFFFD")
}

func decodeUTF16(raw []byte, order binary.ByteOrder) string {
	n := len(raw) / 2
	if n == 0 {
		return ""
	}
	u16 := make([]uint16, n)
	for i := range n {
		u16[i] = order.Uint16(raw[i*2 : i*2+2])
	}
	return string(utf16.Decode(u16))
}

func sanitizePreviewText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\t' || r >= 0x20 {
			if r != 0x7f {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func sanitizeCell(s string) string {
	clean := strings.TrimSpace(sanitizePreviewText(s))
	return truncateRunes(clean, maxCellRunes)
}

func truncateRunes(s string, maxR int) string {
	if maxR <= 0 || utf8.RuneCountInString(s) <= maxR {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxR {
			break
		}
		b.WriteRune(r)
		count++
	}
	b.WriteRune('…')
	return b.String()
}

func truncateBytesValidUTF8(s string, maxB int) string {
	if len(s) <= maxB {
		return s
	}
	cut := maxB
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
