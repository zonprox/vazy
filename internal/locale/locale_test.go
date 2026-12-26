package locale

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vazy/internal/storage"
)

func TestNormalizeAndHelpers(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw      string
		want     string
		wantVI   bool
		wantLang string
	}{
		{"", EN, false, "English"},
		{"en", EN, false, "English"},
		{"EN-US", EN, false, "English"},
		{"vi", VI, true, "Vietnamese"},
		{"VI", VI, true, "Vietnamese"},
		{"vi-VN", VI, true, "Vietnamese"},
		{"vi_VN", VI, true, "Vietnamese"},
		{"fr", EN, false, "English"},
	}

	for _, tc := range cases {
		if got := Normalize(tc.raw); got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.raw, got, tc.want)
		}
		if got := IsVI(tc.raw); got != tc.wantVI {
			t.Errorf("IsVI(%q) = %v, want %v", tc.raw, got, tc.wantVI)
		}
		if got := LanguageName(tc.raw); got != tc.wantLang {
			t.Errorf("LanguageName(%q) = %q, want %q", tc.raw, got, tc.wantLang)
		}
	}

	if got := TaskStatusLabel(VI, "in_progress"); got != "Đang làm" {
		t.Fatalf("TaskStatusLabel(vi, in_progress) = %q, want Đang làm", got)
	}
	if got := TaskStatusLabel(EN, "in_progress"); got != "in_progress" {
		t.Fatalf("TaskStatusLabel(en, in_progress) = %q, want in_progress", got)
	}
	if got := TaskAutoStatusNote(VI, "done", 100); !strings.Contains(got, "Trạng thái: Hoàn thành (100%)") {
		t.Fatalf("unexpected VI auto status note: %q", got)
	}
	if got := TaskAutoStatusNote(EN, "done", 100); got != "Status: done (100%)" {
		t.Fatalf("unexpected EN auto status note: %q", got)
	}
	if got := OverdueTaskAlert(VI, "Công việc", "Gửi báo giá", "overdue"); !strings.Contains(got, "Công việc quá hạn") {
		t.Fatalf("unexpected VI overdue alert: %q", got)
	}
	if got := TaskConfirmationAlert(VI, "AB12", "Work", "Khách A", "Gửi hợp đồng"); !strings.Contains(got, "Cần xác nhận tạo công việc") {
		t.Fatalf("unexpected VI task confirmation alert: %q", got)
	}
	if got := NewTaskTrackedAlert(VI, "Work", "Gửi hợp đồng", "Khách A"); !strings.Contains(got, "Đã ghi nhận công việc mới") {
		t.Fatalf("unexpected VI new task alert: %q", got)
	}
}

func TestLoadOwnerLocaleFromDB(t *testing.T) {
	t.Parallel()

	if got := LoadOwnerLocale(t.Context(), nil); got != EN {
		t.Fatalf("LoadOwnerLocale(nil) = %q, want %q", got, EN)
	}

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "locale.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	if got := LoadOwnerLocale(t.Context(), db); got != EN {
		t.Fatalf("LoadOwnerLocale(empty db) = %q, want %q", got, EN)
	}

	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO admin_accounts (id, username, display_name, password_hash, preferred_locale, created_at, updated_at)
		VALUES (1, 'admin', 'Admin', 'hash', 'vi', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("insert admin: %v", err)
	}
	if got := LoadOwnerLocale(t.Context(), db); got != VI {
		t.Fatalf("LoadOwnerLocale(vi) = %q, want %q", got, VI)
	}

	if _, err := db.SQL().ExecContext(t.Context(), `UPDATE admin_accounts SET preferred_locale = 'en' WHERE id = 1`); err != nil {
		t.Fatalf("update locale: %v", err)
	}
	if got := LoadOwnerLocale(t.Context(), db); got != EN {
		t.Fatalf("LoadOwnerLocale(en) = %q, want %q", got, EN)
	}
}
