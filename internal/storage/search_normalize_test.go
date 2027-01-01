package storage

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeSearchText(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "whitespace_only", in: "   \t\n  ", want: ""},
		{name: "vietnamese_nfc", in: "Hợp đồng Dự án ĐẶC BIỆT tháng 12", want: "hop dong du an dac biet thang 12"},
		{name: "vietnamese_nfd", in: "Ho\u0323p đo\u0302\u0300ng Đu\u031b\u0301c", want: "hop dong duc"},
		{name: "collapse_spaces", in: "  xin   chào\n\tViệt   Nam  ", want: "xin chao viet nam"},
		{name: "all_vietnamese_vowels", in: "àáảãạằắẳẵặầấẩẫậèéẻẽẹềếểễệìíỉĩịòóỏõọồốổỗộờớởỡợùúủũụừứửữựỳýỷỹỵđĐ", want: "aaaaaaaaaaaaaaaeeeeeeeeeeiiiiiooooooooooooooouuuuuuuuuuyyyyydd"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := NormalizeSearchText(tc.in); got != tc.want {
				t.Fatalf("NormalizeSearchText(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestExtractAttachmentSearchNames(t *testing.T) {
	t.Parallel()

	if got := ExtractAttachmentSearchNames(""); got != "" {
		t.Fatalf("empty = %q, want empty", got)
	}
	if got := ExtractAttachmentSearchNames("[]"); got != "" {
		t.Fatalf("empty array = %q, want empty", got)
	}
	if got := ExtractAttachmentSearchNames("{bad json"); got != "" {
		t.Fatalf("malformed json = %q, want empty", got)
	}

	raw := `[{"file_name":"Bao_Cao_Q4.pdf","title":"Báo cáo quý 4"},{"file_name":"Bao_Cao_Q4.pdf","title":"  "},{"file_name":"hop-dong.docx","title":"hop-dong.docx"}]`
	got := ExtractAttachmentSearchNames(raw)
	want := "Bao_Cao_Q4.pdf Báo cáo quý 4 hop-dong.docx"
	if got != want {
		t.Fatalf("ExtractAttachmentSearchNames = %q, want %q", got, want)
	}
}

func TestBuildInboxSearchDocument(t *testing.T) {
	t.Parallel()

	doc := BuildInboxSearchDocument(
		"Gửi anh hợp đồng mới",
		"Nội dung PDF: Thanh toán đợt 1",
		`[{"file_name":"HopDong_2027.pdf","title":"Hợp đồng 2027"}]`,
	)
	want := "gui anh hop dong moi noi dung pdf: thanh toan dot 1 hopdong_2027.pdf hop dong 2027"
	if doc != want {
		t.Fatalf("BuildInboxSearchDocument = %q, want %q", doc, want)
	}
	if empty := BuildInboxSearchDocument("  ", "", "[]"); empty != "" {
		t.Fatalf("expected empty doc, got %q", empty)
	}
}

func TestBuildInboxFTSQueryAndSQLiteSafety(t *testing.T) {
	t.Parallel()

	expr, normQ, tokens := BuildInboxFTSQuery(`  Hợp   đồng "2027" AND OR NOT NEAR * ^ : (test)  `)
	if normQ != `hop dong "2027" and or not near * ^ : (test)` {
		t.Fatalf("unexpected normQuery: %q", normQ)
	}
	// Token cap is 8; punctuation-only tokens ("*", "^", ":") are skipped.
	wantTokens := []string{"hop", "dong", "2027", "and", "or", "not", "near", "test"}
	if len(tokens) != len(wantTokens) {
		t.Fatalf("tokens = %v, want %v", tokens, wantTokens)
	}
	for i := range wantTokens {
		if tokens[i] != wantTokens[i] {
			t.Fatalf("tokens[%d] = %q, want %q", i, tokens[i], wantTokens[i])
		}
	}
	wantExpr := `"hop"* "dong"* "2027"* "and"* "or"* "not"* "near"* "test"*`
	if expr != wantExpr {
		t.Fatalf("ftsExpr = %q, want %q", expr, wantExpr)
	}

	// Verify 9+ tokens cap at 8.
	_, _, capped := BuildInboxFTSQuery("mot hai ba bon nam sau bay tam chin muoi")
	if len(capped) != 8 {
		t.Fatalf("len(capped) = %d, want 8", len(capped))
	}

	// Verify zero FTS5 syntax errors across adversarial inputs against real SQLite FTS5.
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "fts_query.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.SQL().ExecContext(t.Context(), `INSERT INTO inbox_message_fts(search_text) VALUES ('hop dong and or not near 2027 test')`); err != nil {
		t.Fatalf("insert test fts row: %v", err)
	}

	adversarial := []string{
		`Hợp đồng AND OR NOT NEAR`,
		`"""***^^^:::((()))`,
		`"hop"* OR "x" AND NOT "y"`,
		`--- +++ !!! ???`,
		`2027 test`,
	}
	for _, raw := range adversarial {
		qExpr, _, _ := BuildInboxFTSQuery(raw)
		if qExpr == "" {
			continue
		}
		var cnt int
		if err := db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM inbox_message_fts WHERE inbox_message_fts MATCH ?`, qExpr).Scan(&cnt); err != nil {
			t.Fatalf("FTS5 MATCH failed for %q -> %q: %v", raw, qExpr, err)
		}
	}
}

func TestBuildSearchSnippet(t *testing.T) {
	t.Parallel()

	longText := strings.Repeat("Đây là đoạn mở đầu rất dài không liên quan. ", 4) +
		"Hợp đồng đặc biệt của dự án Vazy đã được ký kết xong." +
		strings.Repeat(" Đoạn kết thúc rất dài phía sau.", 4)

	snippet, source, fileName := BuildSearchSnippet(longText, "OCR text", "file.pdf", "hop dong dac biet", 60)
	if source != "text" || fileName != "" {
		t.Fatalf("source=%q fileName=%q, want text and empty", source, fileName)
	}
	if !strings.Contains(snippet, "Hợp đồng đặc biệt") {
		t.Fatalf("expected original Vietnamese diacritics preserved in snippet: %q", snippet)
	}
	if !strings.HasPrefix(snippet, "…") || !strings.HasSuffix(snippet, "…") {
		t.Fatalf("expected leading and trailing ellipsis in truncated snippet: %q", snippet)
	}

	// Media extract match priority when text doesn't match.
	snippet, source, fileName = BuildSearchSnippet("Xem ảnh nhé", "Hóa đơn thanh toán tháng 5", "img.png", "hoa don", 140)
	if source != "media_extract" || fileName != "" || !strings.Contains(snippet, "Hóa đơn") {
		t.Fatalf("unexpected media_extract result: snippet=%q source=%q file=%q", snippet, source, fileName)
	}

	// Attachment filename match priority when text and media_extract don't match.
	snippet, source, fileName = BuildSearchSnippet("Gửi anh file", "", "Biên bản nghiệm thu 2027.pdf", "bien ban", 140)
	if source != "attachment" || fileName != "Biên bản nghiệm thu 2027.pdf" || snippet != "Biên bản nghiệm thu 2027.pdf" {
		t.Fatalf("unexpected attachment result: snippet=%q source=%q file=%q", snippet, source, fileName)
	}

	// Pre-decomposed combining marks safety.
	decomposed := strings.Repeat("a", 50) + "Ho\u0323p đo\u0302\u0300ng" + strings.Repeat("b", 50)
	snippet, source, _ = BuildSearchSnippet(decomposed, "", "", "hop dong", 30)
	if source != "text" || !strings.Contains(snippet, "Ho\u0323p đo\u0302\u0300ng") {
		t.Fatalf("expected decomposed Vietnamese text intact, got %q", snippet)
	}
}
