// Package zalo implements Vazy's clean-room multi-account Personal Zalo runtime,
// isolating per-account CookieJars, HTTP/SOCKS5 proxies, WebSocket listeners,
// Anti-Ban limiters, and full Zalo Personal API operations.
package zalo

import (
	"context"
	"encoding/json/jsontext"
)

// AccountStatus represents the lifecycle state of a Personal Zalo account runtime.
type AccountStatus string

const (
	StatusDisconnected           AccountStatus = "disconnected"
	StatusQRPending              AccountStatus = "qr_pending"
	StatusConnecting             AccountStatus = "connecting"
	StatusConnected              AccountStatus = "connected"
	StatusPausedDuplicateSession AccountStatus = "paused_duplicate_session"
	StatusSessionExpired         AccountStatus = "session_expired"
	StatusRateLimited            AccountStatus = "rate_limited"
	StatusError                  AccountStatus = "error"
)

// IncomingEventType identifies events emitted on AccountManager.Events().
type IncomingEventType string

const (
	EventMessage        IncomingEventType = "message"
	EventUndo           IncomingEventType = "undo"
	EventDelete         IncomingEventType = "delete"
	EventReaction       IncomingEventType = "reaction"
	EventTyping         IncomingEventType = "typing"
	EventDelivered      IncomingEventType = "delivered"
	EventSeen           IncomingEventType = "seen"
	EventUploadProgress IncomingEventType = "upload_progress"
	EventFriendEvent    IncomingEventType = "friend_event"
	EventGroupEvent     IncomingEventType = "group_event"
	EventSyncEvent      IncomingEventType = "sync_event"
	EventSyncBatch      IncomingEventType = "sync_batch"
	EventUnreadCleared  IncomingEventType = "unread_cleared"
	EventStatusChange   IncomingEventType = "status_change"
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
	Type       string         `json:"type"`
	URL        string         `json:"url"`
	ThumbURL   string         `json:"thumb_url,omitempty"`
	FileName   string         `json:"file_name,omitempty"`
	FileSize   int64          `json:"file_size,omitempty"`
	MIME       string         `json:"mime,omitempty"`
	Width      int            `json:"width,omitempty"`
	Height     int            `json:"height,omitempty"`
	Duration   int            `json:"duration,omitempty"`
	StickerID  int            `json:"sticker_id,omitempty"`
	StickerCat int            `json:"sticker_cat_id,omitempty"`
	Payload    map[string]any `json:"payload,omitempty"`
}

// IncomingEvent conveys normalized Personal Zalo messages, receipts, typing,
// reactions, undo notices, upload progress, friend/group/sync events, and status transitions.
type IncomingEvent struct {
	AccountID      string            `json:"account_id"`
	Type           IncomingEventType `json:"type"`
	ThreadID       string            `json:"thread_id"`
	ThreadType     string            `json:"thread_type"` // "user" | "group"
	ZaloMsgID      string            `json:"zalo_msg_id"`
	CliMsgID       string            `json:"cli_msg_id"`
	RealMsgID      string            `json:"real_msg_id,omitempty"`
	SenderUID      string            `json:"sender_uid"`
	SenderName     string            `json:"sender_name"`
	MsgType        string            `json:"msg_type"`
	Text           string            `json:"text"`
	Mentions       []Mention         `json:"mentions,omitempty"`
	Styles         []TextStyle       `json:"styles,omitempty"`
	Attachments    []AttachmentMeta  `json:"attachments,omitempty"`
	QuoteMsgID     string            `json:"quote_msg_id,omitempty"`
	ReplyQuote     *QuoteSpec        `json:"reply_quote,omitempty"`
	IsSelf         bool              `json:"is_self"`
	IsEncrypted    bool              `json:"is_encrypted,omitempty"`
	IsHistorical   bool              `json:"is_historical,omitempty"`
	PersistedMsgID string            `json:"persisted_msg_id,omitempty"`
	FTSIndexed     bool              `json:"-"`
	IsRecalled     bool              `json:"is_recalled,omitempty"`
	RecalledAt     int64             `json:"recalled_at,omitempty"`
	RecalledBy     string            `json:"recalled_by,omitempty"`
	TimestampMs    int64             `json:"timestamp_ms"`
	At             int64             `json:"at,omitempty"`
	Status         int               `json:"status,omitempty"`
	SubType        string            `json:"sub_type,omitempty"`
	TTL            int64             `json:"ttl,omitempty"`
	PropertyExt    jsontext.Value    `json:"property_ext,omitempty"`
	ActorUID       string            `json:"actor_uid,omitempty"`
	TargetUID      string            `json:"target_uid,omitempty"`
	TargetUIDs     []string          `json:"target_uids,omitempty"`
	FileID         string            `json:"file_id,omitempty"`
	ClientFileID   string            `json:"client_file_id,omitempty"`
	FileURL        string            `json:"file_url,omitempty"`
	RawPayload     jsontext.Value    `json:"raw_payload,omitempty"`
	NewStatus      AccountStatus     `json:"new_status,omitempty"`
	Reason         string            `json:"reason,omitempty"`
	BatchMode      string            `json:"batch_mode,omitempty"`
	BatchPhase     string            `json:"batch_phase,omitempty"`
	ThreadIDs      []string          `json:"thread_ids,omitempty"`
	BatchCount     int               `json:"batch_count,omitempty"`
	TotalSynced    int               `json:"total_synced,omitempty"`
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
	ThreadID    string     `json:"thread_id"`
	ThreadType  string     `json:"thread_type"` // "user" | "group"
	Text        string     `json:"text"`
	ClientMsgID string     `json:"client_msg_id,omitempty"`
	QuoteMsgID  string     `json:"quote_msg_id,omitempty"`
	Quote       *QuoteSpec `json:"quote,omitempty"`
	Mentions    []Mention  `json:"mentions,omitempty"`
	Urgency     string     `json:"urgency,omitempty"` // "" | "important" | "urgent"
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
	UID          string `json:"uid"`
	Name         string `json:"name"`
	ZaloName     string `json:"zalo_name,omitempty"`
	Username     string `json:"username,omitempty"`
	AvatarURL    string `json:"avatar_url"`
	CoverURL     string `json:"cover_url,omitempty"`
	Phone        string `json:"phone,omitempty"`
	Gender       int    `json:"gender,omitempty"`
	DOB          string `json:"dob,omitempty"`
	BioStatus    string `json:"bio_status,omitempty"`
	GlobalID     string `json:"global_id,omitempty"`
	IsFriend     bool   `json:"is_friend,omitempty"`
	LastActionAt int64  `json:"last_action_at,omitempty"`
}

// GroupInfo describes a Zalo group and its member UIDs.
type GroupInfo struct {
	GroupID     string         `json:"group_id"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	GroupType   int            `json:"group_type,omitempty"`
	AvatarURL   string         `json:"avatar_url"`
	CreatorUID  string         `json:"creator_uid,omitempty"`
	AdminUIDs   []string       `json:"admin_uids,omitempty"`
	MemberUIDs  []string       `json:"member_uids"`
	TotalMember int            `json:"total_member,omitempty"`
	MaxMember   int            `json:"max_member,omitempty"`
	GlobalID    string         `json:"global_id,omitempty"`
	Settings    map[string]any `json:"settings,omitempty"`
}

// ReminderInfo describes a Zalo chat/group reminder.
type ReminderInfo struct {
	ReminderID string `json:"reminder_id"`
	ThreadID   string `json:"thread_id"`
	Title      string `json:"title"`
	Emoji      string `json:"emoji,omitempty"`
	StartAt    int64  `json:"start_at"`
	RepeatMode int    `json:"repeat_mode"`
}

// ReminderResponseInfo describes a participant's response to a reminder.
type ReminderResponseInfo struct {
	UserID string `json:"user_id"`
	Status int    `json:"status"`
}

// BoardItem describes a group or 1-1 board note, poll, reminder, or pinned message.
type BoardItem struct {
	ID          string   `json:"id"`
	Type        string   `json:"type"` // "note" | "poll" | "pinned_msg" | "reminder"
	Title       string   `json:"title"`
	CreatorUID  string   `json:"creator_uid,omitempty"`
	IsPinned    bool     `json:"is_pinned,omitempty"`
	Options     []string `json:"options,omitempty"`
	CreatedAt   int64    `json:"created_at"`
	MsgID       string   `json:"msg_id,omitempty"`
	CliMsgID    string   `json:"cli_msg_id,omitempty"`
	GlobalMsgID string   `json:"global_msg_id,omitempty"`
}

// LabelInfo describes a conversation label.
type LabelInfo struct {
	ID            string   `json:"id"`
	Text          string   `json:"text"`
	TextKey       string   `json:"text_key,omitempty"`
	Color         string   `json:"color"`
	Emoji         string   `json:"emoji,omitempty"`
	Offset        int      `json:"offset,omitempty"`
	Conversations []string `json:"conversations,omitempty"`
}

// AttachmentResult describes an uploaded Personal Zalo attachment.
type AttachmentResult struct {
	FileID       string `json:"file_id,omitempty"`
	ClientFileID string `json:"client_file_id,omitempty"`
	FileURL      string `json:"file_url"`
	NormalURL    string `json:"normal_url,omitempty"`
	HdURL        string `json:"hd_url,omitempty"`
	ThumbURL     string `json:"thumb_url,omitempty"`
	FileName     string `json:"file_name"`
	FileSize     int64  `json:"file_size"`
	FileType     string `json:"file_type"`
	Width        int    `json:"width,omitempty"`
	Height       int    `json:"height,omitempty"`
	Checksum     string `json:"checksum,omitempty"`
}

// LinkPreview describes metadata parsed by Zalo's link parser.
type LinkPreview struct {
	URL         string         `json:"url"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	ThumbURL    string         `json:"thumb_url"`
	Src         string         `json:"src,omitempty"`
	Media       map[string]any `json:"media,omitempty"`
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
	AutoRecoverKick bool          `json:"auto_recover_kick"`
	WSLastAliveMs   int64         `json:"ws_last_alive_ms"`
	LastConnectedAt int64         `json:"last_connected_at"`
}

// AccountManager defines the clean-room Personal Zalo multi-account supervisor contract,
// composed from all 9 domain operation interfaces.
type AccountManager interface {
	LifecycleOps
	ChatOps
	MediaOps
	ConversationOps
	SocialOps
	GroupOps
	BoardOps
	ProfileOps
	BusinessOps
}

// ChatStealthPolicy controls client-side suppression of outbound Zalo presence/receipt calls.
type ChatStealthPolicy struct {
	BlockSeen      bool
	BlockTyping    bool
	BlockDelivered bool
}

// MediaArchiveRequest describes attachments of a newly persisted message to archive.
type MediaArchiveRequest struct {
	AccountID    string
	ThreadID     string
	MessageID    string
	Attachments  []AttachmentMeta
	PinnedRecall bool
}

// MediaArchiveSink receives asynchronous media-archiving, emergency-rescue, and
// account-deletion cleanup notifications from Manager without import cycles.
type MediaArchiveSink interface {
	EnqueueMessageMedia(req MediaArchiveRequest)
	EmergencyRescue(ctx context.Context, accountID string, messageIDs []string)
	DeleteAccountBlobs(ctx context.Context, accountID string) error
}
