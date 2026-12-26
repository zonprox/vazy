// Package locale provides owner workspace locale resolution and bilingual (EN/VI)
// formatting for backend notifications, task digests, and Official Zalo Bot messages.
package locale

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

const (
	// EN is the canonical English locale code.
	EN = "en"
	// VI is the canonical Vietnamese locale code.
	VI = "vi"
)

// SQLGetter is satisfied by *storage.DB without creating an import cycle.
type SQLGetter interface {
	SQL() *sql.DB
}

// Normalize maps raw locale inputs into canonical "en" or "vi" (default "en").
func Normalize(raw string) string {
	norm := strings.ToLower(strings.TrimSpace(raw))
	if norm == VI || strings.HasPrefix(norm, "vi-") || strings.HasPrefix(norm, "vi_") {
		return VI
	}
	return EN
}

// IsVI reports whether the normalized locale is Vietnamese.
func IsVI(loc string) bool {
	return Normalize(loc) == VI
}

// LanguageName returns the English name of the locale for AI system prompts.
func LanguageName(loc string) string {
	if IsVI(loc) {
		return "Vietnamese"
	}
	return "English"
}

// LoadOwnerLocale reads admin_accounts.preferred_locale (id = 1), defaulting to EN.
func LoadOwnerLocale(ctx context.Context, db SQLGetter) string {
	if db == nil || db.SQL() == nil {
		return EN
	}
	var raw string
	if err := db.SQL().QueryRowContext(ctx, `SELECT preferred_locale FROM admin_accounts WHERE id = 1`).Scan(&raw); err != nil {
		return EN
	}
	return Normalize(raw)
}

// TaskStatusLabel returns a human-readable localized label for a task status.
func TaskStatusLabel(loc, status string) string {
	if !IsVI(loc) {
		return status
	}
	switch strings.TrimSpace(status) {
	case "new":
		return "Mới"
	case "in_progress":
		return "Đang làm"
	case "waiting":
		return "Đang chờ"
	case "done":
		return "Hoàn thành"
	case "overdue":
		return "Quá hạn"
	case "archived":
		return "Đã lưu trữ"
	default:
		return status
	}
}

// DefaultAccountLabel returns the localized fallback label when an account label is blank.
func DefaultAccountLabel(loc string) string {
	if IsVI(loc) {
		return "Tài khoản"
	}
	return "Account"
}

// DefaultContactLabel returns the localized fallback label when a contact name is blank.
func DefaultContactLabel(loc string) string {
	if IsVI(loc) {
		return "Liên hệ"
	}
	return "Contact"
}

// TaskCreatedNote formats the initial task_updates note when a task is created.
func TaskCreatedNote(loc string) string {
	if IsVI(loc) {
		return "Đã tạo công việc"
	}
	return "Task created"
}

// TaskAutoStatusNote formats the automatic task_updates note when status or progress changes without a custom note.
func TaskAutoStatusNote(loc, status string, progressPct int) string {
	if IsVI(loc) {
		return fmt.Sprintf("Trạng thái: %s (%d%%)", TaskStatusLabel(loc, status), progressPct)
	}
	return fmt.Sprintf("Status: %s (%d%%)", status, progressPct)
}

// MorningBriefHeading returns the localized heading for the Morning Brief digest.
func MorningBriefHeading(loc string) string {
	if IsVI(loc) {
		return "Điểm tin buổi sáng"
	}
	return "Morning Brief"
}

// EODDigestHeading returns the localized heading for the End-of-Day digest.
func EODDigestHeading(loc string) string {
	if IsVI(loc) {
		return "Tổng kết cuối ngày"
	}
	return "EOD Digest"
}

// OnDemandBriefHeading returns the localized heading for `/brief`.
func OnDemandBriefHeading(loc string) string {
	if IsVI(loc) {
		return "Tóm tắt công việc"
	}
	return "Brief"
}

// DigestEmpty formats an empty task digest message.
func DigestEmpty(loc, heading string) string {
	if IsVI(loc) {
		return fmt.Sprintf("*%s*\nKhông có công việc đang mở.", heading)
	}
	return fmt.Sprintf("*%s*\nNo open tasks.", heading)
}

// DigestHeader formats the header line of a non-empty task digest.
func DigestHeader(loc, heading string, count int) string {
	if IsVI(loc) {
		return fmt.Sprintf("*%s* (%d đang mở)\n", heading, count)
	}
	return fmt.Sprintf("*%s* (%d open)\n", heading, count)
}

// DigestMore formats the overflow line of a task digest.
func DigestMore(loc string, remaining int) string {
	if IsVI(loc) {
		return fmt.Sprintf("…và %d công việc khác.", remaining)
	}
	return fmt.Sprintf("…and %d more.", remaining)
}

// OverdueTaskAlert formats a proactive overdue task alert.
func OverdueTaskAlert(loc, accountLabel, title, status string) string {
	if IsVI(loc) {
		return fmt.Sprintf("*Công việc quá hạn* [%s]\n• %s (trạng thái: %s)", accountLabel, title, TaskStatusLabel(loc, status))
	}
	return fmt.Sprintf("*Overdue Task* [%s]\n• %s (status: %s)", accountLabel, title, status)
}

// TaskFollowupAlert formats a proactive owner-only task progress check-in.
func TaskFollowupAlert(loc, accountLabel, title, status string, progressPct int, threadName, taskID string) string {
	var b strings.Builder
	if IsVI(loc) {
		fmt.Fprintf(&b, "*Nhắc cập nhật tiến độ* [%s]\n• %s (%s, %d%%)", accountLabel, title, TaskStatusLabel(loc, status), progressPct)
		if threadName != "" {
			fmt.Fprintf(&b, "\nTừ: %s", threadName)
		}
		fmt.Fprintf(&b, "\nID: `%s` — Trả lời `/progress %s <0-100%%> [ghi chú]` để cập nhật.", taskID, taskID)
		return b.String()
	}
	fmt.Fprintf(&b, "*Task Progress Check-In* [%s]\n• %s (%s, %d%%)", accountLabel, title, status, progressPct)
	if threadName != "" {
		fmt.Fprintf(&b, "\nFrom: %s", threadName)
	}
	fmt.Fprintf(&b, "\nID: `%s` — Reply `/progress %s <0-100%%> [note]` to update.", taskID, taskID)
	return b.String()
}

// ApprovalActionAlert formats a bot notification for a non-reply pending approval action.
func ApprovalActionAlert(loc, shortCode, accountLabel, threadName, actionType, sourceQuote string) string {
	if IsVI(loc) {
		return fmt.Sprintf("*Cần duyệt* (`%s`)\nTài khoản: %s\nHội thoại: %s\nThao tác: `%s`\nTin nhắn: %s\nTrả lời `/approve %s` hoặc `/reject %s`",
			shortCode, accountLabel, threadName, actionType, sourceQuote, shortCode, shortCode)
	}
	return fmt.Sprintf("*Approval Needed* (`%s`)\nAccount: %s\nThread: %s\nAction: `%s`\nQuote: %s\nReply `/approve %s` or `/reject %s`",
		shortCode, accountLabel, threadName, actionType, sourceQuote, shortCode, shortCode)
}

// ApprovalReplyAlert formats a bot notification for a pending reply draft approval.
func ApprovalReplyAlert(loc, shortCode, accountLabel, threadName, sourceQuote, draft string) string {
	if IsVI(loc) {
		return fmt.Sprintf("*Cần duyệt* (`%s`)\nTài khoản: %s\nHội thoại: %s\nTin nhắn: %s\nBản nháp: %s\nTrả lời `/approve %s` hoặc `/reject %s`",
			shortCode, accountLabel, threadName, sourceQuote, draft, shortCode, shortCode)
	}
	return fmt.Sprintf("*Approval Needed* (`%s`)\nAccount: %s\nThread: %s\nQuote: %s\nDraft: %s\nReply `/approve %s` or `/reject %s`",
		shortCode, accountLabel, threadName, sourceQuote, draft, shortCode, shortCode)
}

// TaskConfirmationAlert formats a bot notification when AI task creation requires owner confirmation.
func TaskConfirmationAlert(loc, shortCode, accountLabel, threadName, title string) string {
	if IsVI(loc) {
		return fmt.Sprintf("*Cần xác nhận tạo công việc* (`%s`)\nTài khoản: %s\nHội thoại: %s\nCông việc: %s\nTrả lời `/approve %s` hoặc `/reject %s`",
			shortCode, accountLabel, threadName, title, shortCode, shortCode)
	}
	return fmt.Sprintf("*Task Confirmation Needed* (`%s`)\nAccount: %s\nThread: %s\nTask: %s\nReply `/approve %s` or `/reject %s`",
		shortCode, accountLabel, threadName, title, shortCode, shortCode)
}

// RequesterTaskConfirmPrompt formats a fallback Zalo reply asking the task requester to confirm before recording a task.
func RequesterTaskConfirmPrompt(loc, title string) string {
	if IsVI(loc) {
		return fmt.Sprintf("Xác nhận giúp mình ghi nhận công việc \"%s\" nhé?", title)
	}
	return fmt.Sprintf("Could you confirm you'd like me to track the task \"%s\"?", title)
}

// NewTaskTrackedAlert formats a bot notification when AI automatically tracks a new task.
func NewTaskTrackedAlert(loc, accountLabel, title, threadName string) string {
	if IsVI(loc) {
		alert := fmt.Sprintf("*Đã ghi nhận công việc mới* [%s]\n• %s", accountLabel, title)
		if threadName != "" {
			alert += "\nTừ: " + threadName
		}
		return alert
	}
	alert := fmt.Sprintf("*New Task Tracked* [%s]\n• %s", accountLabel, title)
	if threadName != "" {
		alert += "\nFrom: " + threadName
	}
	return alert
}

// OpenTasksEmpty returns the empty state text for `/tasks`.
func OpenTasksEmpty(loc string) string {
	if IsVI(loc) {
		return "Không có công việc đang mở."
	}
	return "No open tasks."
}

// OpenTasksHeader returns the header line for `/tasks`.
func OpenTasksHeader(loc string, count int) string {
	if IsVI(loc) {
		return fmt.Sprintf("*Công việc đang mở (%d)*\n", count)
	}
	return fmt.Sprintf("*Open Tasks (%d)*\n", count)
}

// PendingApprovalsEmpty returns the empty state text for `/pending`.
func PendingApprovalsEmpty(loc string) string {
	if IsVI(loc) {
		return "Không có mục chờ duyệt nào."
	}
	return "No pending approvals."
}

// PendingApprovalsHeader returns the header line for `/pending`.
func PendingApprovalsHeader(loc string, count int) string {
	if IsVI(loc) {
		return fmt.Sprintf("*Đang chờ duyệt (%d)*\n", count)
	}
	return fmt.Sprintf("*Pending Approvals (%d)*\n", count)
}

// ApprovedReply formats the confirmation reply for `/approve`.
func ApprovedReply(loc, shortCode string) string {
	if IsVI(loc) {
		return fmt.Sprintf("Đã duyệt và thực hiện `%s`.", shortCode)
	}
	return fmt.Sprintf("Approved `%s` and sent.", shortCode)
}

// EditedSentReply formats the confirmation reply for `/edit`.
func EditedSentReply(loc, shortCode string) string {
	if IsVI(loc) {
		return fmt.Sprintf("Đã chỉnh sửa và gửi `%s`.", shortCode)
	}
	return fmt.Sprintf("Edited and sent `%s`.", shortCode)
}

// RejectedReply formats the confirmation reply for `/reject`.
func RejectedReply(loc, shortCode string) string {
	if IsVI(loc) {
		return fmt.Sprintf("Đã từ chối `%s`.", shortCode)
	}
	return fmt.Sprintf("Rejected `%s`.", shortCode)
}

// PausedReply formats the confirmation reply for `/pause`.
func PausedReply(loc, threadRef string, until int64) string {
	if IsVI(loc) {
		return fmt.Sprintf("Đã tạm dừng AI trên `%s` đến <t:%d>.", threadRef, until)
	}
	return fmt.Sprintf("Paused AI on `%s` until <t:%d>.", threadRef, until)
}

// ResumedReply formats the confirmation reply for `/resume`.
func ResumedReply(loc, threadRef string) string {
	if IsVI(loc) {
		return fmt.Sprintf("Đã bật lại AI trên `%s`.", threadRef)
	}
	return fmt.Sprintf("Resumed AI on `%s`.", threadRef)
}

// SpecifyConversationReply returns the prompt shown when `/pause` or `/resume` cannot resolve an account.
func SpecifyConversationReply(loc string) string {
	if IsVI(loc) {
		return "Hãy dùng bot đã gắn tài khoản, hoặc chờ có tin nhắn trong hội thoại đó."
	}
	return "Specify a conversation on a bound bot, or wait until a conversation is active."
}

// NoAccountsConnected returns the empty state text for `/status`.
func NoAccountsConnected(loc string) string {
	if IsVI(loc) {
		return "Chưa có tài khoản Zalo cá nhân nào được kết nối."
	}
	return "No Personal Zalo accounts connected."
}

// ZaloAccountsHeading returns the heading for the accounts list in `/status`.
func ZaloAccountsHeading(loc string) string {
	if IsVI(loc) {
		return "*Tài khoản Zalo*"
	}
	return "*Zalo Accounts*"
}

// UsageReply formats a command usage message.
func UsageReply(loc, usage string) string {
	if IsVI(loc) {
		return fmt.Sprintf("Cách dùng: `%s`", usage)
	}
	return fmt.Sprintf("Usage: `%s`", usage)
}

// UnknownCommandReply formats an unknown command message.
func UnknownCommandReply(loc, cmd string) string {
	if IsVI(loc) {
		return fmt.Sprintf("Không nhận diện được lệnh `%s`. Gửi `/help` để xem danh sách lệnh.", cmd)
	}
	return fmt.Sprintf("Unknown command `%s`. Send `/help` for available commands.", cmd)
}

// UnknownCommandWithHelp formats an unknown command message followed by help text.
func UnknownCommandWithHelp(loc, cmd, help string) string {
	if IsVI(loc) {
		return fmt.Sprintf("Không nhận diện được lệnh `%s`.\n\n%s", cmd, help)
	}
	return fmt.Sprintf("Unknown command `%s`.\n\n%s", cmd, help)
}

// HelpHeading returns the localized heading for `/help`.
func HelpHeading(loc string) string {
	if IsVI(loc) {
		return "*Các lệnh Vazy Bot*"
	}
	return "*Vazy Bot Commands*"
}

// TaskUpdatedReply formats the confirmation reply for `/progress`.
func TaskUpdatedReply(loc, title, status string, pct int, note string) string {
	if IsVI(loc) {
		reply := fmt.Sprintf("Đã cập nhật *%s*: `%s` (%d%%)", title, TaskStatusLabel(loc, status), pct)
		if note != "" {
			reply += "\nGhi chú: " + note
		}
		return reply
	}
	reply := fmt.Sprintf("Updated *%s*: `%s` (%d%%)", title, status, pct)
	if note != "" {
		reply += "\nNote: " + note
	}
	return reply
}

// MessageRecalledHeader formats the heading of a debounced recall alert.
func MessageRecalledHeader(loc, accountLabel, threadName string) string {
	if IsVI(loc) {
		return fmt.Sprintf("*[%s] Tin nhắn bị thu hồi* tại %s\n", accountLabel, threadName)
	}
	return fmt.Sprintf("*[%s] Message Recalled* in %s\n", accountLabel, threadName)
}

// MessageRecalledMore formats the overflow suffix on a recall alert.
func MessageRecalledMore(loc string, remaining int) string {
	if IsVI(loc) {
		return fmt.Sprintf("(+%d tin khác)", remaining)
	}
	return fmt.Sprintf("(+%d more)", remaining)
}

// EncryptedMessagePlaceholder returns the localized placeholder for encrypted messages.
func EncryptedMessagePlaceholder(loc string) string {
	if IsVI(loc) {
		return "[Tin nhắn được mã hóa]"
	}
	return "[Encrypted message]"
}

// RecalledMessagePlaceholder returns the localized placeholder for recalled messages without text.
func RecalledMessagePlaceholder(loc string) string {
	if IsVI(loc) {
		return "[Tin nhắn đã thu hồi]"
	}
	return "[Recalled message]"
}

// FriendRequestAlert formats an account-tagged friend request alert.
func FriendRequestAlert(loc, tag, who, senderUID, message string) string {
	var msg string
	if IsVI(loc) {
		msg = fmt.Sprintf("*Lời mời kết bạn mới* %s\nTừ: %s (`%s`)", tag, who, senderUID)
		if message != "" {
			msg += "\nLời nhắn: " + message
		}
		return msg
	}
	msg = fmt.Sprintf("*New Friend Request* %s\nFrom: %s (`%s`)", tag, who, senderUID)
	if message != "" {
		msg += "\nMessage: " + message
	}
	return msg
}

// GroupInviteAlert formats an account-tagged group invitation alert.
func GroupInviteAlert(loc, tag, groupName, groupID, inviterUID string) string {
	if IsVI(loc) {
		return fmt.Sprintf("*Lời mời vào nhóm* %s\nNhóm: %s (`%s`)\nNgười mời: `%s`", tag, groupName, groupID, inviterUID)
	}
	return fmt.Sprintf("*Group Invite* %s\nGroup: %s (`%s`)\nInvited by: `%s`", tag, groupName, groupID, inviterUID)
}

// MentionAlert formats an account-tagged @mention alert.
func MentionAlert(loc, tag, thread, sender, snippet string) string {
	if IsVI(loc) {
		return fmt.Sprintf("*Thông báo nhắc tên* %s\nHội thoại: %s\nTừ: %s\n%s", tag, thread, sender, snippet)
	}
	return fmt.Sprintf("*Mention Alert* %s\nThread: %s\nFrom: %s\n%s", tag, thread, sender, snippet)
}

// UpcomingReminderAlert formats an account-tagged upcoming reminder alert.
func UpcomingReminderAlert(loc, tag, title, threadID, dueStr string) string {
	var msg string
	if IsVI(loc) {
		msg = fmt.Sprintf("*Nhắc hẹn sắp tới* %s\nTiêu đề: %s\nHội thoại: `%s`", tag, title, threadID)
		if dueStr != "" {
			msg += "\nHạn: " + dueStr
		}
		return msg
	}
	msg = fmt.Sprintf("*Upcoming Reminder* %s\nTitle: %s\nThread: `%s`", tag, title, threadID)
	if dueStr != "" {
		msg += "\nDue: " + dueStr
	}
	return msg
}

// NoAIProviderReply returns the localized message when no AI provider is configured.
func NoAIProviderReply(loc string) string {
	if IsVI(loc) {
		return "Chưa cấu hình nhà cung cấp AI. Hãy thiết lập trong Cài đặt -> Nhà cung cấp AI."
	}
	return "No AI provider is configured. Configure one in Settings -> AI Providers."
}
