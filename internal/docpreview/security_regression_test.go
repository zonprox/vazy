package docpreview

import (
	"bytes"
	"strings"
	"testing"
)

// Regression test for S4-3: XLSX column reference signed-int overflow.
func TestXLSXColumnIndexOverflowRejected(t *testing.T) {
	t.Parallel()

	if idx := parseXLSXColIndex("A1"); idx != 0 {
		t.Fatalf("parseXLSXColIndex(A1) = %d, want 0", idx)
	}
	if idx := parseXLSXColIndex("XFD1"); idx != 16383 {
		t.Fatalf("parseXLSXColIndex(XFD1) = %d, want 16383", idx)
	}
	// Overflow / absurd column letters must clamp safely to maxXLSXColIndex (>= maxSheetCols, never negative overflow).
	for _, bad := range []string{"XFE1", "ZZZZZ1", "ZZZZZZZZZZZZZZZZZZZZ1"} {
		if idx := parseXLSXColIndex(bad); idx < maxSheetCols || idx > maxXLSXColIndex {
			t.Fatalf("parseXLSXColIndex(%q) = %d, want in [%d, %d]", bad, idx, maxSheetCols, maxXLSXColIndex)
		}
	}
}

// Regression test for S4-4: deeply nested JSON pretty-print memory blowup.
func TestJSONDeepIndentBounded(t *testing.T) {
	t.Parallel()

	const depth = 2000
	deep := strings.Repeat("[", depth) + "1" + strings.Repeat("]", depth)
	res, err := Extract("deep.json", "application/json", []byte(deep))
	if err != nil {
		t.Fatalf("Extract deep JSON returned unexpected error: %v", err)
	}
	if len(res.Text) > maxTextBytes+64 {
		t.Fatalf("deep JSON preview exceeded maxTextBytes bound: got %d bytes", len(res.Text))
	}
}

// Regression test for S4-5: single-line million-comma CSV blowup.
func TestCSVSingleLineBombBounded(t *testing.T) {
	t.Parallel()

	line := strings.Repeat("a,", 120_000) + "a\n"
	res, err := Extract("bomb.csv", "text/csv", []byte(line))
	if err != nil {
		t.Fatalf("Extract single-line CSV bomb returned unexpected error: %v", err)
	}
	if !res.Truncated {
		t.Fatal("expected single-line CSV bomb to be truncated")
	}
	if len(res.Sheets) > 0 && len(res.Sheets[0].Headers) > maxSheetCols {
		t.Fatalf("expected <= %d headers, got %d", maxSheetCols, len(res.Sheets[0].Headers))
	}
}

// Regression test for S4-2: PDF ObjStm signed integer overflow guard.
func TestPDFObjStmSignedOverflowSafe(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	buf.WriteString("1 0 obj << /Type /ObjStm /N 1 /First 9223372036854775800 /Length 12 >> stream\n2 9999999999\nendstream endobj\n")
	buf.WriteString("%%EOF\n")

	// Must not panic or OOM on huge /First or /ObjStm offsets.
	_, _ = Extract("overflow.pdf", "application/pdf", buf.Bytes())
}
