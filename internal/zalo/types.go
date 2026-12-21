// Package zalo implements Vazy's clean-room multi-account Personal Zalo runtime,
// isolating per-account CookieJars, HTTP/SOCKS5 proxies, WebSocket listeners,
// Anti-Ban limiters, and Tier 1 + Tier 2 API operations.
package zalo

import "context"

// AccountStatus represents the lifecycle state of a Personal Zalo account runtime.
type AccountStatus string

const (
	StatusDisconnected           AccountStatus = "disconnected"
	StatusQRPending              AccountStatus = "qr_pending"
	StatusConnecting             AccountStatus = "connecting"
	StatusConnected              AccountStatus = "connected"
	StatusPausedDuplicateSession AccountStatus = "paused_duplicate_session"
	StatusRateLimited            AccountStatus = "rate_limited"
	StatusError                  AccountStatus = "error"
)

// IncomingEventType identifies events emitted on AccountManager.Events().
type IncomingEventType string

const (
	EventMessage      IncomingEventType = "message"
	EventUndo         IncomingEventType = "undo"
	EventReaction     IncomingEventType = "reaction"
	EventTyping       IncomingEventType = "typing"
	EventDelivered    IncomingEventType = "delivered"
	EventSeen         IncomingEventType = "seen"
	EventStatusChange IncomingEventType = "status_change"
)

// Mention describes an @mention span inside a Personal Zalo message.
type Mention struct {
	UID  string `json:"uid"`
	Pos  int    `json:"pos"`
	Len  int    `json:"len"`
	Type int    `json:"type,omitempty"`
}

// AttachmentMeta describes normalized media metadata on an incoming message.
type AttachmentMeta struct {
	Type     string `json:"type"`
	URL      string `json:"url"`
	ThumbURL string `json:"thumb_url,omitempty"`
	FileName string `json:"file_name,omitempty"`
	FileSize int64  `json:"file_size,omitempty"`
	MIME     string `json:"mime,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Duration int    `json:"duration,omitempty"`
}

// IncomingEvent conveys normalized Personal Zalo messages, receipts, typing,
// reactions, undo notices, and runtime status transitions.
type IncomingEvent struct {
	AccountID    string            `json:"account_id"`
	Type         IncomingEventType `json:"type"`
	ThreadID     string            `json:"thread_id"`
	ThreadType   string            `json:"thread_type"` // "user" | "group"
	ZaloMsgID    string            `json:"zalo_msg_id"`
	CliMsgID     string            `json:"cli_msg_id"`
	SenderUID    string            `json:"sender_uid"`
	SenderName   string            `json:"sender_name"`
	MsgType      string            `json:"msg_type"`
	Text         string            `json:"text"`
	Mentions     []Mention         `json:"mentions,omitempty"`
	Attachments  []AttachmentMeta  `json:"attachments,omitempty"`
	QuoteMsgID   string            `json:"quote_msg_id,omitempty"`
	IsSelf       bool              `json:"is_self"`
	IsHistorical bool              `json:"is_historical,omitempty"`
	TimestampMs  int64             `json:"timestamp_ms"`
	NewStatus    AccountStatus     `json:"new_status,omitempty"`
	Reason       string            `json:"reason,omitempty"`
}

// QRSession conveys live QR login states during StartQRLogin.
type QRSession struct {
	SessionID    string `json:"session_id"`
	QRPNGData    string `json:"qr_png_data"`
	Status       string `json:"status"` // waiting_scan | second_scan_required | waiting_confirm | confirmed | declined | expired | error
	ExpiresAt    int64  `json:"expires_at"`
	DisplayName  string `json:"display_name,omitempty"`
	AvatarURL    string `json:"avatar_url,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

// SendTextRequest specifies an outbound Personal Zalo message.
type SendTextRequest struct {
	ThreadID   string    `json:"thread_id"`
	ThreadType string    `json:"thread_type"` // "user" | "group"
	Text       string    `json:"text"`
	QuoteMsgID string    `json:"quote_msg_id,omitempty"`
	Mentions   []Mention `json:"mentions,omitempty"`
	Urgency    string    `json:"urgency,omitempty"` // "" | "important" | "urgent"
}

// ThreadInfo describes a synced Personal Zalo direct or group conversation.
type ThreadInfo struct {
	ThreadID   string   `json:"thread_id"`
	ThreadType string   `json:"thread_type"` // "user" | "group"
	Name       string   `json:"name"`
	AvatarURL  string   `json:"avatar_url"`
	Labels     []string `json:"labels,omitempty"`
}

// UserInfo describes a Zalo user profile.
type UserInfo struct {
	UID       string `json:"uid"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
	Phone     string `json:"phone,omitempty"`
}

// GroupInfo describes a Zalo group and its member UIDs.
type GroupInfo struct {
	GroupID    string   `json:"group_id"`
	Name       string   `json:"name"`
	AvatarURL  string   `json:"avatar_url"`
	MemberUIDs []string `json:"member_uids"`
}

// ReminderInfo describes a Zalo chat/group reminder.
type ReminderInfo struct {
	ReminderID string `json:"reminder_id"`
	ThreadID   string `json:"thread_id"`
	Title      string `json:"title"`
	StartAt    int64  `json:"start_at"`
	RepeatMode int    `json:"repeat_mode"`
}

// ReminderResponseInfo describes a participant's response to a reminder.
type ReminderResponseInfo struct {
	UserID string `json:"user_id"`
	Status int    `json:"status"`
}

// BoardItem describes a group board note or poll.
type BoardItem struct {
	ID        string   `json:"id"`
	Type      string   `json:"type"` // "note" | "poll"
	Title     string   `json:"title"`
	Options   []string `json:"options,omitempty"`
	CreatedAt int64    `json:"created_at"`
}

// LabelInfo describes a conversation label.
type LabelInfo struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Color string `json:"color"`
}

// AttachmentResult describes an uploaded Personal Zalo attachment.
type AttachmentResult struct {
	FileURL  string `json:"file_url"`
	FileName string `json:"file_name"`
	FileSize int64  `json:"file_size"`
	FileType string `json:"file_type"`
}

// LinkPreview describes metadata parsed by Zalo's link parser.
type LinkPreview struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	ThumbURL    string `json:"thumb_url"`
}

// AccountDTO is the public non-secret representation of a persisted Personal Zalo account.
type AccountDTO struct {
	ID              string        `json:"id"`
	ZaloUID         string        `json:"zalo_uid"`
	Label           string        `json:"label"`
	ColorTag        string        `json:"color_tag"`
	DisplayName     string        `json:"display_name"`
	AvatarURL       string        `json:"avatar_url"`
	HasProxy        bool          `json:"has_proxy"`
	HasSession      bool          `json:"has_session"`
	Status          AccountStatus `json:"status"`
	LastError       string        `json:"last_error"`
	Enabled         bool          `json:"enabled"`
	LastConnectedAt int64         `json:"last_connected_at"`
}

// AccountManager defines the clean-room Personal Zalo multi-account supervisor contract.
type AccountManager interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	Events() <-chan IncomingEvent
	StartQRLogin(ctx context.Context, label string, proxyURL string) (accountID string, qr <-chan QRSession, err error)
	ImportCookieSession(ctx context.Context, label, cookiesJSON, imei, userAgent, proxyURL string) (accountID string, err error)
	ReconnectAccount(ctx context.Context, accountID string) error
	DisconnectAccount(ctx context.Context, accountID string) error
	DeleteAccount(ctx context.Context, accountID string) error
	UpdateProxy(ctx context.Context, accountID string, proxyURL string) error
	// Tier 1 Messaging & Social Graph
	SendText(ctx context.Context, accountID string, req SendTextRequest) (zaloMsgID string, err error)
	SendSeen(ctx context.Context, accountID, threadID, threadType, msgID string) error
	SendDelivered(ctx context.Context, accountID, threadID, threadType, msgID string) error
	SendTyping(ctx context.Context, accountID, threadID, threadType string) error
	AddReaction(ctx context.Context, accountID, threadID, threadType, msgID, icon string) error
	UndoMessage(ctx context.Context, accountID, threadID, threadType, msgID, cliMsgID string) error
	RequestOldMessages(ctx context.Context, accountID, threadID, threadType, lastMsgID string) error
	SyncFriendsAndGroups(ctx context.Context, accountID string) ([]ThreadInfo, error)
	GetUserInfo(ctx context.Context, accountID string, uids []string) ([]UserInfo, error)
	GetGroupInfo(ctx context.Context, accountID string, groupIDs []string) ([]GroupInfo, error)
	GetGroupMembersInfo(ctx context.Context, accountID string, memberUIDs []string) ([]UserInfo, error)
	FetchCloudHistory(ctx context.Context, accountID, threadID, threadType string) (int, error)
	// Tier 2 Assistant Extensions (Reminders, Board, Labels, Media, Sync v2)
	CreateReminder(ctx context.Context, accountID, threadID, threadType, title string, startAt int64) (string, error)
	EditReminder(ctx context.Context, accountID, threadID, threadType, reminderID, title string, startAt int64) error
	RemoveReminder(ctx context.Context, accountID, threadID, threadType, reminderID string) error
	GetReminders(ctx context.Context, accountID, threadID, threadType string) ([]ReminderInfo, error)
	GetReminderResponses(ctx context.Context, accountID, reminderID string) ([]ReminderResponseInfo, error)
	CreateNote(ctx context.Context, accountID, groupID, title string, pin bool) (string, error)
	EditNote(ctx context.Context, accountID, groupID, noteID, title string, pin bool) error
	CreatePoll(ctx context.Context, accountID, groupID, question string, options []string, multiChoice bool) (string, error)
	VotePoll(ctx context.Context, accountID, pollID string, optionIDs []int) error
	GetBoardList(ctx context.Context, accountID, groupID string) ([]BoardItem, error)
	GetLabels(ctx context.Context, accountID string) ([]LabelInfo, error)
	UpdateLabels(ctx context.Context, accountID string, labels []LabelInfo) error
	UploadAttachment(ctx context.Context, accountID, threadID, threadType, fileName string, data []byte) (AttachmentResult, error)
	SendVoice(ctx context.Context, accountID, threadID, threadType, voiceURL string, ttl int) (string, error)
	SendLink(ctx context.Context, accountID, threadID, threadType, linkURL, title string) (string, error)
	ParseLink(ctx context.Context, accountID, linkURL string) (LinkPreview, error)
	TriggerSyncV2(ctx context.Context, accountID string) error // serialized via 1-at-a-time semaphore
}
