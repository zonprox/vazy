package zalo

import (
	"context"
	"encoding/json/jsontext"
)

// TextStyle specifies a rich-text formatting span on an outbound Zalo message.
type TextStyle struct {
	Start      int    `json:"start"`
	Len        int    `json:"len"`
	Style      string `json:"st"`
	IndentSize int    `json:"indentSize,omitempty"`
}

// QuoteSpec provides message quote metadata for reply messages.
type QuoteSpec struct {
	MsgID       string `json:"qmsg_id"`
	CliMsgID    string `json:"qmsg_cli_id"`
	OwnerUID    string `json:"qmsg_owner"`
	OwnerName   string `json:"qmsg_owner_name,omitempty"`
	MsgType     int    `json:"qmsg_type"`
	Timestamp   int64  `json:"qmsg_ts"`
	Text        string `json:"qmsg"`
	Attach      string `json:"qmsg_attach,omitempty"`
	TTL         int64  `json:"qmsg_ttl,omitempty"`
	IsEncrypted bool   `json:"is_encrypted,omitempty"`
}

// SyncOldMessagesResult summarizes a full directory, conversation-state, and old-message sync pass.
type SyncOldMessagesResult struct {
	ThreadsSynced   int `json:"threads_synced"`
	MessagesSynced  int `json:"messages_synced"`
	ReactionsSynced int `json:"reactions_synced"`
	CloudSynced     int `json:"cloud_synced"`
}

// AttachmentUpload represents an inline or pre-uploaded attachment bundled with SendMessage.
type AttachmentUpload struct {
	FileName string `json:"file_name,omitempty"`
	Data     []byte `json:"-"`
	FileURL  string `json:"file_url,omitempty"`
	FileID   string `json:"file_id,omitempty"`
	FileType string `json:"file_type,omitempty"` // "image" | "file"
	FileSize int64  `json:"file_size,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
}

// SendMessageRequest extends SendTextRequest with styles, quote, TTL, and bundled attachments.
type SendMessageRequest struct {
	ThreadID    string             `json:"thread_id"`
	ThreadType  string             `json:"thread_type"` // "user" | "group"
	Text        string             `json:"text"`
	Styles      []TextStyle        `json:"styles,omitempty"`
	QuoteMsgID  string             `json:"quote_msg_id,omitempty"`
	Quote       *QuoteSpec         `json:"quote,omitempty"`
	Mentions    []Mention          `json:"mentions,omitempty"`
	Urgency     string             `json:"urgency,omitempty"` // "" | "important" | "urgent"
	TTL         int64              `json:"ttl,omitempty"`
	Attachments []AttachmentUpload `json:"-"`
}

// SendMessageResult returns the sent message ID and any uploaded attachments.
type SendMessageResult struct {
	MsgID       string             `json:"msg_id"`
	Attachments []AttachmentResult `json:"attachments,omitempty"`
}

// ForwardMessageRequest specifies parameters to forward text or media to one or more threads.
type ForwardMessageRequest struct {
	ThreadIDs  []string `json:"thread_ids"`
	ThreadType string   `json:"thread_type"` // "user" | "group"
	Message    string   `json:"message"`
	MsgType    string   `json:"msg_type,omitempty"`
	MsgInfo    string   `json:"msg_info,omitempty"`
	Reference  string   `json:"reference,omitempty"`
	FwLvl      int      `json:"fw_lvl,omitempty"`
	TTL        int64    `json:"ttl,omitempty"`
}

// DeleteMessageRequest specifies parameters to delete a message locally or for everyone.
type DeleteMessageRequest struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
	MsgID      string `json:"msg_id"`
	CliMsgID   string `json:"cli_msg_id"`
	OwnerUID   string `json:"owner_uid,omitempty"`
	OnlyMe     bool   `json:"only_me"`
}

// DeleteMessageItem identifies one message inside a DeleteMessagesBatchRequest.
type DeleteMessageItem struct {
	MsgID    string `json:"msg_id"`
	CliMsgID string `json:"cli_msg_id"`
	OwnerUID string `json:"owner_uid,omitempty"`
}

// DeleteMessagesBatchRequest deletes multiple messages in one thread via Zalo's native msgs[] API.
type DeleteMessagesBatchRequest struct {
	ThreadID   string              `json:"thread_id"`
	ThreadType string              `json:"thread_type"`
	Items      []DeleteMessageItem `json:"items"`
	OnlyMe     bool                `json:"only_me"`
}

// AddReactionRequest specifies full reaction parameters (56 icons + NONE removal).
type AddReactionRequest struct {
	ThreadID   string           `json:"thread_id"`
	ThreadType string           `json:"thread_type"`
	MsgID      string           `json:"msg_id"`
	CliMsgID   string           `json:"cli_msg_id"`
	Icon       string           `json:"icon"`
	RMsg       []map[string]any `json:"r_msg,omitempty"`
}

// ReceiptMessage specifies full message metadata for batched seenv2 / deliveredv2 receipts.
type ReceiptMessage struct {
	CliMsgID    string `json:"cli_msg_id"`
	GlobalMsgID string `json:"global_msg_id"`
	SenderUID   string `json:"sender_uid"`
	DestUID     string `json:"dest_uid"`
	MsgType     int    `json:"msg_type"`
	St          int    `json:"st"`
	At          int64  `json:"at"`
	Cmd         int    `json:"cmd"`
	Timestamp   int64  `json:"timestamp"`
}

// SendVideoRequest specifies options for sending a video message.
type SendVideoRequest struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
	VideoURL   string `json:"video_url"`
	ThumbURL   string `json:"thumb_url"`
	DurationMs int    `json:"duration_ms"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	FileSize   int64  `json:"file_size,omitempty"`
	FileName   string `json:"file_name,omitempty"`
	Checksum   string `json:"checksum,omitempty"`
	TTL        int64  `json:"ttl,omitempty"`
}

// SendVoiceRequest specifies options for sending a voice message.
type SendVoiceRequest struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
	VoiceURL   string `json:"voice_url"`
	M4AURL     string `json:"m4a_url,omitempty"`
	FileSize   int64  `json:"file_size,omitempty"`
	TTL        int    `json:"ttl,omitempty"`
}

// SendLinkRequest specifies options for sending a link message.
type SendLinkRequest struct {
	ThreadID   string         `json:"thread_id"`
	ThreadType string         `json:"thread_type"`
	URL        string         `json:"url"`
	Message    string         `json:"message,omitempty"`
	Title      string         `json:"title"`
	Desc       string         `json:"desc,omitempty"`
	ThumbURL   string         `json:"thumb_url,omitempty"`
	Src        string         `json:"src,omitempty"`
	Media      map[string]any `json:"media,omitempty"`
	TTL        int64          `json:"ttl,omitempty"`
}

// ScanURLResult describes Zalo URL safety scan results.
type ScanURLResult struct {
	URL        string `json:"url"`
	Status     int    `json:"status"`
	IsSafe     bool   `json:"is_safe"`
	RiskLevel  string `json:"risk_level,omitempty"`
	WarningMsg string `json:"warning_msg,omitempty"`
}

// SendCardRequest specifies parameters to send a Zalo contact card.
type SendCardRequest struct {
	ThreadID      string `json:"thread_id"`
	ThreadType    string `json:"thread_type"`
	UserID        string `json:"user_id"`
	QRCodeURL     string `json:"qr_code_url,omitempty"`
	PhoneBookName string `json:"phone_book_name,omitempty"`
	Native        bool   `json:"native,omitempty"`
	PhoneReq      bool   `json:"phone_req,omitempty"`
	TTL           int64  `json:"ttl,omitempty"`
}

// SendFriendCardRequest specifies parameters to send a native Zalo contact card.
type SendFriendCardRequest struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
	UserID     string `json:"user_id"`
	PhoneReq   bool   `json:"phone_req,omitempty"`
	TTL        int64  `json:"ttl,omitempty"`
}

// SendGIFRequest specifies parameters to send an animated GIF message.
type SendGIFRequest struct {
	URL        string `json:"url"`
	PreviewURL string `json:"preview_url,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	Title      string `json:"title,omitempty"`
	TTL        int64  `json:"ttl,omitempty"`
}

// SendCustomStickerRequest specifies parameters to send a custom animated or static WebP sticker.
type SendCustomStickerRequest struct {
	AnimatedWebPURL string `json:"animated_webp_url"`
	StaticThumbURL  string `json:"static_thumb_url"`
	Width           int    `json:"width"`
	Height          int    `json:"height"`
	FrameCount      int    `json:"frame_count,omitempty"`
	ByteSize        int64  `json:"byte_size,omitempty"`
	MIME            string `json:"mime,omitempty"`
	TTL             int64  `json:"ttl,omitempty"`
}

// MessageStatusInfo describes delivery and read receipt status for a sent message.
type MessageStatusInfo struct {
	MsgID       string   `json:"msg_id"`
	Status      int      `json:"status"`
	Delivered   []string `json:"delivered,omitempty"`
	Seen        []string `json:"seen,omitempty"`
	DeliveredAt int64    `json:"delivered_at,omitempty"`
	SeenAt      int64    `json:"seen_at,omitempty"`
}

// FriendPinInput specifies parameters to pin a 1-1 message.
type FriendPinInput struct {
	FriendUID   string `json:"friend_uid"`
	MsgID       string `json:"msg_id"`
	CliMsgID    string `json:"cli_msg_id,omitempty"`
	GlobalMsgID string `json:"global_msg_id,omitempty"`
	MsgType     string `json:"msg_type,omitempty"`
	Title       string `json:"title,omitempty"`
}

// PersonalTodoRecord describes a Zalo personal To-Do entry.
type PersonalTodoRecord struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Content   string `json:"content,omitempty"`
	Completed bool   `json:"completed"`
	DueAt     int64  `json:"due_at,omitempty"`
	CreatedAt int64  `json:"created_at,omitempty"`
}

// PersonalTodoInput specifies fields to create a Zalo personal To-Do.
type PersonalTodoInput struct {
	Title   string `json:"title"`
	Content string `json:"content,omitempty"`
	DueAt   int64  `json:"due_at,omitempty"`
}

// SendBankCardRequest specifies parameters to send a VN bank / VietQR card.
type SendBankCardRequest struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
	BinBank    string `json:"bin_bank"`
	NumAccBank string `json:"num_acc_bank"`
	NameAcc    string `json:"name_acc"`
	TTL        int64  `json:"ttl,omitempty"`
}

// StickerCategory describes a Zalo sticker pack category.
type StickerCategory struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	IconURL    string `json:"icon_url,omitempty"`
	TotalCount int    `json:"total_count,omitempty"`
	Status     int    `json:"status,omitempty"`
}

// StickerItem describes an individual Zalo sticker.
type StickerItem struct {
	ID          int    `json:"id"`
	CateID      int    `json:"cate_id"`
	Type        int    `json:"type"`
	Text        string `json:"text,omitempty"`
	URI         string `json:"uri,omitempty"`
	StickerURL  string `json:"sticker_url"`
	WebpURL     string `json:"webp_url,omitempty"`
	SpriteURL   string `json:"sprite_url,omitempty"`
	ThumbURL    string `json:"thumb_url,omitempty"`
	TotalFrames int    `json:"total_frames,omitempty"`
	Duration    int    `json:"duration,omitempty"`
}

// GiphyCategory describes a Giphy category.
type GiphyCategory struct {
	Name       string `json:"name"`
	NameEncode string `json:"name_encoded"`
	ThumbURL   string `json:"thumb_url,omitempty"`
}

// GiphyGif describes a Giphy GIF item.
type GiphyGif struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	PreviewURL string `json:"preview_url"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
}

// MuteInfo describes a muted conversation entry.
type MuteInfo struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
	MuteUntil  int64  `json:"mute_until"`
}

// ArchivedConversation describes an archived thread.
type ArchivedConversation struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
}

// HiddenConversation describes a hidden conversation entry.
type HiddenConversation struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
}

// AutoDeleteSetting describes a conversation auto-delete TTL entry.
type AutoDeleteSetting struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
	TTLMs      int64  `json:"ttl_ms"`
}

// LabelState describes labels alongside their monotonic version.
type LabelState struct {
	Labels  []LabelInfo `json:"labels"`
	Version int64       `json:"version"`
}

// LastOnlineInfo describes online/last-seen status for a user.
type LastOnlineInfo struct {
	UID          string `json:"uid"`
	IsOnline     bool   `json:"is_online"`
	LastOnlineAt int64  `json:"last_online_at"`
	ShowOnline   bool   `json:"show_online"`
}

// FriendRequestInfo describes a received, sent, or recommended friend request.
type FriendRequestInfo struct {
	UID         string `json:"user_id"`
	DisplayName string `json:"display_name"`
	AvatarURL   string `json:"avatar_url"`
	Message     string `json:"message,omitempty"`
	Source      int    `json:"source,omitempty"`
	Type        int    `json:"type,omitempty"`
	IsSeen      bool   `json:"is_seen,omitempty"`
	CreatedAt   int64  `json:"created_at,omitempty"`
}

// FriendRequestStatus describes the relationship/request state with a target user.
type FriendRequestStatus struct {
	UID           string `json:"uid"`
	IsFriend      bool   `json:"is_friend"`
	IsRequested   bool   `json:"is_requested"`
	IsReceiving   bool   `json:"is_receiving"`
	IsBlocked     bool   `json:"is_blocked"`
	IsFeedBlocked bool   `json:"is_feed_blocked"`
}

// CreateGroupRequest specifies parameters to create a new Zalo group.
type CreateGroupRequest struct {
	Name       string   `json:"name"`
	MemberUIDs []string `json:"member_uids"`
	AvatarData []byte   `json:"-"`
	AvatarName string   `json:"-"`
}

// GroupSettings captures the 10 group permission flags plus moderation flags.
type GroupSettings struct {
	BlockName        *bool `json:"block_name,omitempty"`
	SignAdminMsg     *bool `json:"sign_admin_msg,omitempty"`
	AddMemberOnly    *bool `json:"add_member_only,omitempty"`
	SetTopicOnly     *bool `json:"set_topic_only,omitempty"`
	EnableMsgHistory *bool `json:"enable_msg_history,omitempty"`
	JoinAppr         *bool `json:"join_appr,omitempty"`
	LockCreatePost   *bool `json:"lock_create_post,omitempty"`
	LockCreatePoll   *bool `json:"lock_create_poll,omitempty"`
	LockSendMsg      *bool `json:"lock_send_msg,omitempty"`
	LockViewMember   *bool `json:"lock_view_member,omitempty"`
	BlockedMembers   []any `json:"blocked_members,omitempty"`
	BannFeature      int   `json:"bann_feature,omitempty"`
	DirtyMedia       int   `json:"dirty_media,omitempty"`
	BanDuration      int   `json:"ban_duration,omitempty"`
}

// GroupLinkInfo describes a group invite link.
type GroupLinkInfo struct {
	GroupID      string `json:"group_id"`
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	AvatarURL    string `json:"avatar_url"`
	Link         string `json:"link"`
	Enabled      bool   `json:"enabled"`
	TotalMembers int    `json:"total_members,omitempty"`
}

// GroupInviteBoxEntry describes a pending invitation in the group invite box.
type GroupInviteBoxEntry struct {
	GroupID      string `json:"group_id"`
	GroupName    string `json:"group_name"`
	AvatarURL    string `json:"avatar_url"`
	InviterUID   string `json:"inviter_uid"`
	TotalMembers int    `json:"total_members"`
}

// CreatePollRequest specifies full poll creation options.
type CreatePollRequest struct {
	GroupID           string   `json:"group_id"`
	Question          string   `json:"question"`
	Options           []string `json:"options"`
	ExpiredTime       int64    `json:"expired_time,omitempty"`
	AllowMultiChoices bool     `json:"allow_multi_choices"`
	AllowAddNewOption bool     `json:"allow_add_new_option"`
	HideVotePreview   bool     `json:"hide_vote_preview"`
	IsAnonymous       bool     `json:"is_anonymous"`
}

// PollOption describes a single poll option with vote counts.
type PollOption struct {
	OptionID int    `json:"option_id"`
	Content  string `json:"content"`
	Votes    int    `json:"votes"`
	Voted    bool   `json:"voted"`
}

// PollDetail describes full poll state.
type PollDetail struct {
	PollID            string       `json:"poll_id"`
	GroupID           string       `json:"group_id"`
	Question          string       `json:"question"`
	CreatorUID        string       `json:"creator_uid"`
	AllowMultiChoices bool         `json:"allow_multi_choices"`
	AllowAddNewOption bool         `json:"allow_add_new_option"`
	HideVotePreview   bool         `json:"hide_vote_preview"`
	IsAnonymous       bool         `json:"is_anonymous"`
	IsClosed          bool         `json:"is_closed"`
	ExpiredTime       int64        `json:"expired_time"`
	Options           []PollOption `json:"options"`
}

// CreateReminderRequest specifies full reminder creation options.
type CreateReminderRequest struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
	Title      string `json:"title"`
	Emoji      string `json:"emoji,omitempty"`
	StartAt    int64  `json:"start_at"`
	RepeatMode int    `json:"repeat_mode"`
}

// EditReminderRequest specifies full reminder update options.
type EditReminderRequest struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
	ReminderID string `json:"reminder_id"`
	Title      string `json:"title"`
	Emoji      string `json:"emoji,omitempty"`
	StartAt    int64  `json:"start_at"`
	RepeatMode int    `json:"repeat_mode"`
}

// AccountProfile describes the authenticated Zalo account's own profile.
type AccountProfile struct {
	UID         string `json:"uid"`
	DisplayName string `json:"display_name"`
	ZaloName    string `json:"zalo_name"`
	AvatarURL   string `json:"avatar_url"`
	CoverURL    string `json:"cover_url,omitempty"`
	Phone       string `json:"phone,omitempty"`
	Gender      int    `json:"gender"`
	DOB         string `json:"dob,omitempty"`
	BioStatus   string `json:"bio_status,omitempty"`
	Username    string `json:"username,omitempty"`
}

// UpdateProfileRequest specifies editable profile fields.
type UpdateProfileRequest struct {
	Name   string `json:"name"`
	DOB    string `json:"dob"`
	Gender int    `json:"gender"`
}

// AvatarItem describes a profile avatar entry.
type AvatarItem struct {
	PhotoID  string `json:"photo_id"`
	ThumbURL string `json:"thumb_url"`
	FullURL  string `json:"full_url"`
	IsActive bool   `json:"is_active,omitempty"`
}

// ZaloSettings models the 12 Zalo privacy & preference settings.
type ZaloSettings struct {
	ViewBirthday        int `json:"view_birthday"`
	ShowOnlineStatus    int `json:"show_online_status"`
	DisplaySeenStatus   int `json:"display_seen_status"`
	AcceptStrangerMsg   int `json:"accept_stranger_msg"`
	AcceptStrangerCall  int `json:"accept_stranger_call"`
	AddFriendViaPhone   int `json:"addfriend_via_phone"`
	AddFriendViaQR      int `json:"addfriend_via_qr"`
	AddFriendViaGroup   int `json:"addfriend_via_group"`
	AddFriendViaContact int `json:"addfriend_via_contact"`
	ShowSuggestFriend   int `json:"show_suggest_friend"`
	ArchivedChatStatus  int `json:"archived_chat_status"`
	EnableQuickMessage  int `json:"quick_message_status"`
}

// LinkedDevice describes a linked Zalo device session.
type LinkedDevice struct {
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
	Platform   string `json:"platform"`
	LastActive int64  `json:"last_active"`
	IsCurrent  bool   `json:"is_current"`
}

// QuickMessage describes a Zalo quick reply template.
type QuickMessage struct {
	ID      string         `json:"id"`
	Keyword string         `json:"keyword"`
	Title   string         `json:"title"`
	Media   map[string]any `json:"media,omitempty"`
	Version int64          `json:"version,omitempty"`
}

// QuickMessageRequest specifies fields to create or update a quick message.
type QuickMessageRequest struct {
	Keyword string         `json:"keyword"`
	Title   string         `json:"title"`
	Media   map[string]any `json:"media,omitempty"`
}

// BankInfo describes a supported bank directory entry.
type BankInfo struct {
	BIN       string `json:"bin"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	ShortName string `json:"short_name"`
	LogoURL   string `json:"logo_url,omitempty"`
}

// BankAccount describes a saved bank account for transfers / VietQR.
type BankAccount struct {
	ID         string `json:"id"`
	BIN        string `json:"bin"`
	BankName   string `json:"bank_name"`
	BankNumber string `json:"bank_number"`
	HolderName string `json:"holder_name"`
	IsDefault  bool   `json:"is_default"`
}

// BankAccountRequest specifies fields to create or update a saved bank account.
type BankAccountRequest struct {
	BIN        string `json:"bin"`
	BankName   string `json:"bank_name"`
	BankNumber string `json:"bank_number"`
	HolderName string `json:"holder_name"`
	IsDefault  bool   `json:"is_default"`
}

// BizAccountInfo describes zBusiness status.
type BizAccountInfo struct {
	IsBusiness  bool           `json:"is_business"`
	PackageID   string         `json:"package_id,omitempty"`
	PackageName string         `json:"package_name,omitempty"`
	ExpireAt    int64          `json:"expire_at,omitempty"`
	Details     map[string]any `json:"details,omitempty"`
}

// AutoReplyRule describes a zBusiness auto-reply rule.
type AutoReplyRule struct {
	ID        string   `json:"id"`
	Content   string   `json:"content"`
	Enable    bool     `json:"enable"`
	StartTime int64    `json:"start_time"`
	EndTime   int64    `json:"end_time"`
	Scope     int      `json:"scope"`
	UIDs      []string `json:"uids,omitempty"`
}

// AutoReplyRequest specifies fields to create or update an auto-reply rule.
type AutoReplyRequest struct {
	Content   string   `json:"content"`
	Enable    bool     `json:"enable"`
	StartTime int64    `json:"start_time"`
	EndTime   int64    `json:"end_time"`
	Scope     int      `json:"scope"`
	UIDs      []string `json:"uids,omitempty"`
}

// CatalogItem describes a zBusiness product catalog.
type CatalogItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	TotalItems  int    `json:"total_items,omitempty"`
}

// CatalogRequest specifies fields to create or update a catalog.
type CatalogRequest struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ProductCatalogItem describes a zBusiness catalog product.
type ProductCatalogItem struct {
	ID          string   `json:"id"`
	CatalogID   string   `json:"catalog_id"`
	Name        string   `json:"name"`
	Price       string   `json:"price"`
	Description string   `json:"description,omitempty"`
	Photos      []string `json:"photos,omitempty"`
}

// ProductRequest specifies fields to create or update a catalog product.
type ProductRequest struct {
	CatalogID   string   `json:"catalog_id"`
	Name        string   `json:"name"`
	Price       string   `json:"price"`
	Description string   `json:"description,omitempty"`
	Photos      []string `json:"photos,omitempty"`
}

// LifecycleOps covers multi-account lifecycle, session, keep-alive, focus, GID, and sync operations.
type LifecycleOps interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	Events() <-chan IncomingEvent
	StartQRLogin(ctx context.Context, label string, proxyURL string) (accountID string, qr <-chan QRSession, err error)
	ImportCookieSession(ctx context.Context, label, cookiesJSON, imei, userAgent, proxyURL string) (accountID string, err error)
	ReconnectAccount(ctx context.Context, accountID string) error
	DisconnectAccount(ctx context.Context, accountID string) error
	DeleteAccount(ctx context.Context, accountID string) error
	UpdateProxy(ctx context.Context, accountID string, proxyURL string) error
	SetAccountAutoRecoverKick(ctx context.Context, accountID string, enabled bool) (AccountDTO, error)
	LogoutAccount(ctx context.Context, accountID string) error
	KeepAlive(ctx context.Context, accountID string) error
	LostFocus(ctx context.Context, accountID, threadID, threadType string) error
	TriggerSyncV2(ctx context.Context, accountID string) error
	SyncOldMessages(ctx context.Context, accountID string) (SyncOldMessagesResult, error)
	EncryptGlobalID(ctx context.Context, accountID, id string) (string, error)
	DecryptGlobalID(ctx context.Context, accountID string, globalIDs []string) (map[string]string, error)
	SyncMessages(ctx context.Context, accountID, cursor string) (jsontext.Value, error)
}

// ChatOps covers messaging, reactions, receipts, typing, recall/delete, and history.
type ChatOps interface {
	SendText(ctx context.Context, accountID string, req SendTextRequest) (zaloMsgID string, err error)
	SendMessage(ctx context.Context, accountID string, req SendMessageRequest) (SendMessageResult, error)
	ForwardMessage(ctx context.Context, accountID string, req ForwardMessageRequest) ([]string, error)
	SendSeen(ctx context.Context, accountID, threadID, threadType, msgID string) error
	SendSeenBatch(ctx context.Context, accountID, threadID, threadType string, items []ReceiptMessage) error
	SendDelivered(ctx context.Context, accountID, threadID, threadType, msgID string) error
	SendDeliveredBatch(ctx context.Context, accountID, threadID, threadType string, items []ReceiptMessage, seen bool) error
	SendTyping(ctx context.Context, accountID, threadID, threadType string) error
	AddReaction(ctx context.Context, accountID, threadID, threadType, msgID, icon string) error
	AddReactionWithOptions(ctx context.Context, accountID string, req AddReactionRequest) (string, error)
	UndoMessage(ctx context.Context, accountID, threadID, threadType, msgID, cliMsgID string) error
	DeleteMessage(ctx context.Context, accountID string, req DeleteMessageRequest) error
	RequestOldMessages(ctx context.Context, accountID, threadID, threadType, lastMsgID string) error
	FetchCloudHistory(ctx context.Context, accountID, threadID, threadType string) (int, error)
	GetMessageStatus(ctx context.Context, accountID, threadID, threadType, msgID string) (MessageStatusInfo, error)
}

// MediaOps covers uploads, rich media messages, cards, stickers, and Giphy APIs.
type MediaOps interface {
	UploadAttachment(ctx context.Context, accountID, threadID, threadType, fileName string, data []byte) (AttachmentResult, error)
	SendVideo(ctx context.Context, accountID string, req SendVideoRequest) (string, error)
	SendVoice(ctx context.Context, accountID, threadID, threadType, voiceURL string, ttl int) (string, error)
	SendVoiceWithOptions(ctx context.Context, accountID string, req SendVoiceRequest) (string, error)
	SendLink(ctx context.Context, accountID, threadID, threadType, linkURL, title string) (string, error)
	SendLinkWithOptions(ctx context.Context, accountID string, req SendLinkRequest) (string, error)
	ParseLink(ctx context.Context, accountID, linkURL string) (LinkPreview, error)
	ScanURL(ctx context.Context, accountID, targetURL string) (ScanURLResult, error)
	SendSticker(ctx context.Context, accountID, threadID, threadType string, stickerID, cateID, stickerType int) (string, error)
	SendCustomSticker(ctx context.Context, accountID, threadID, threadType string, req SendCustomStickerRequest) (string, error)
	SendCard(ctx context.Context, accountID string, req SendCardRequest) (string, error)
	SendFriendCard(ctx context.Context, accountID string, req SendFriendCardRequest) (string, error)
	SendBankCard(ctx context.Context, accountID string, req SendBankCardRequest) (string, error)
	SendGIF(ctx context.Context, accountID, threadID, threadType string, req SendGIFRequest) (string, error)
	GetPersonalizedStickers(ctx context.Context, accountID string) ([]StickerItem, error)
	UpdatePersonalizedStickers(ctx context.Context, accountID string, stickerIDs []int) error
	GetStickerSuggestion(ctx context.Context, accountID, keyword string) ([]StickerItem, error)
	GetStickerCategories(ctx context.Context, accountID string) ([]StickerCategory, error)
	GetStickerCategoryInfo(ctx context.Context, accountID string, categoryID int) (StickerCategory, error)
	GetStickerCategoryDetail(ctx context.Context, accountID string, categoryID int) ([]StickerItem, error)
	GetStickerSuggestedKeywords(ctx context.Context, accountID string) ([]string, error)
	GetStickers(ctx context.Context, accountID, keyword string) ([]StickerItem, error)
	GetStickersDetail(ctx context.Context, accountID string, stickerIDs []int) ([]StickerItem, error)
	SearchSticker(ctx context.Context, accountID, keyword string, page, count int) ([]StickerItem, error)
	GetTenorStickerMapping(ctx context.Context, accountID, query string) ([]GiphyGif, error)
	GetGiphyCategories(ctx context.Context, accountID string) ([]GiphyCategory, error)
	GetGiphyGifDictionaries(ctx context.Context, accountID, category string) ([]GiphyGif, error)
	GetGiphyGifTrending(ctx context.Context, accountID string, offset, limit int) ([]GiphyGif, error)
	SearchGiphyGif(ctx context.Context, accountID, query string, offset, limit int) ([]GiphyGif, error)
}

// ConversationOps covers conversation pin/mute/unread/archive/hidden/auto-delete/delete and labels.
type ConversationOps interface {
	GetPinConversations(ctx context.Context, accountID string) ([]string, error)
	SetPinnedConversations(ctx context.Context, accountID string, threadIDs []string, pinned bool) error
	GetMute(ctx context.Context, accountID string) ([]MuteInfo, error)
	SetMute(ctx context.Context, accountID, threadID, threadType string, durationSec int64, action int) error
	GetUnreadMark(ctx context.Context, accountID string) ([]string, error)
	AddUnreadMark(ctx context.Context, accountID, threadID, threadType string) error
	RemoveUnreadMark(ctx context.Context, accountID, threadID, threadType string) error
	GetArchivedChatList(ctx context.Context, accountID string) ([]ArchivedConversation, error)
	UpdateArchivedChatList(ctx context.Context, accountID, threadID, threadType string, archive bool) error
	GetHiddenConversations(ctx context.Context, accountID string) ([]HiddenConversation, error)
	SetHiddenConversations(ctx context.Context, accountID string, threads []HiddenConversation, hidden bool, pin string) error
	UpdateHiddenConversPin(ctx context.Context, accountID, oldPin, newPin string) error
	ResetHiddenConversPin(ctx context.Context, accountID string) error
	GetAutoDeleteChat(ctx context.Context, accountID string) ([]AutoDeleteSetting, error)
	UpdateAutoDeleteChat(ctx context.Context, accountID, threadID, threadType string, ttlMs int64) error
	DeleteChat(ctx context.Context, accountID, threadID, threadType, lastMsgID, lastCliMsgID string) error
	GetLabels(ctx context.Context, accountID string) ([]LabelInfo, error)
	GetLabelState(ctx context.Context, accountID string) (LabelState, error)
	UpdateLabels(ctx context.Context, accountID string, labels []LabelInfo) error
	UpdateLabelState(ctx context.Context, accountID string, state LabelState) error
}

// SocialOps covers directory sync, friend discovery, requests, aliases, blocking, and reporting.
type SocialOps interface {
	SyncFriendsAndGroups(ctx context.Context, accountID string) ([]ThreadInfo, error)
	GetAllFriends(ctx context.Context, accountID string) ([]UserInfo, error)
	GetUserInfo(ctx context.Context, accountID string, uids []string) ([]UserInfo, error)
	GetMiniProfiles(ctx context.Context, accountID string, uids []string) ([]UserInfo, error)
	GetExtraFriendInfo(ctx context.Context, accountID string, uids []string) (map[string]map[string]any, error)
	GetCloseFriends(ctx context.Context, accountID string) ([]string, error)
	GetFriendOnlines(ctx context.Context, accountID string) ([]string, error)
	LastOnline(ctx context.Context, accountID, uid string) (LastOnlineInfo, error)
	GetQR(ctx context.Context, accountID string, uids []string) (map[string]string, error)
	FindUser(ctx context.Context, accountID, phone string) (UserInfo, error)
	FindUserByUsername(ctx context.Context, accountID, username string) (UserInfo, error)
	GetMultiUsersByPhones(ctx context.Context, accountID string, phones []string) ([]UserInfo, error)
	SendFriendRequest(ctx context.Context, accountID, uid, message string) error
	AcceptFriendRequest(ctx context.Context, accountID, uid string) error
	RejectFriendRequest(ctx context.Context, accountID, uid string) error
	UndoFriendRequest(ctx context.Context, accountID, uid string) error
	GetSentFriendRequest(ctx context.Context, accountID string) ([]FriendRequestInfo, error)
	GetFriendRecommendations(ctx context.Context, accountID string) ([]FriendRequestInfo, error)
	GetFriendRequestStatus(ctx context.Context, accountID, uid string) (FriendRequestStatus, error)
	RemoveFriend(ctx context.Context, accountID, uid string) error
	GetAliasList(ctx context.Context, accountID string) (map[string]string, error)
	ChangeFriendAlias(ctx context.Context, accountID, uid, alias string) error
	RemoveFriendAlias(ctx context.Context, accountID, uid string) error
	BlockUser(ctx context.Context, accountID, uid string) error
	UnblockUser(ctx context.Context, accountID, uid string) error
	GetBlockedFriends(ctx context.Context, accountID string) ([]UserInfo, error)
	GetProfileExtra(ctx context.Context, accountID, userID string) (map[string]any, error)
	BlockViewFeed(ctx context.Context, accountID, uid string, block bool) error
	GetRelatedFriendGroup(ctx context.Context, accountID, uid string) ([]string, error)
	GetFriendBoardList(ctx context.Context, accountID, uid string) ([]BoardItem, error)
	SendReport(ctx context.Context, accountID, targetID, targetType string, reason int, content string) error
}

// GroupOps covers all 31 group & community management, membership, link, and invite-box APIs.
type GroupOps interface {
	GetAllGroups(ctx context.Context, accountID string) ([]GroupInfo, error)
	GetGroupInfo(ctx context.Context, accountID string, groupIDs []string) ([]GroupInfo, error)
	GetExtraGroupInfo(ctx context.Context, accountID, groupID string) (map[string]any, error)
	GetGroupMembersInfo(ctx context.Context, accountID string, memberUIDs []string) ([]UserInfo, error)
	CreateGroup(ctx context.Context, accountID string, req CreateGroupRequest) (GroupInfo, error)
	ChangeGroupName(ctx context.Context, accountID, groupID, name string) error
	ChangeGroupAvatar(ctx context.Context, accountID, groupID string, imageBytes []byte) error
	UpdateGroupSettings(ctx context.Context, accountID, groupID string, settings GroupSettings) error
	UpgradeGroupToCommunity(ctx context.Context, accountID, groupID string) error
	AddUserToGroup(ctx context.Context, accountID, groupID string, memberUIDs []string) error
	RemoveUserFromGroup(ctx context.Context, accountID, groupID string, memberUIDs []string) error
	InviteUserToGroups(ctx context.Context, accountID, uid string, groupIDs []string) error
	LeaveGroup(ctx context.Context, accountID, groupID string, silent bool) error
	DisperseGroup(ctx context.Context, accountID, groupID string) error
	AddGroupDeputy(ctx context.Context, accountID, groupID string, memberUIDs []string) error
	RemoveGroupDeputy(ctx context.Context, accountID, groupID string, memberUIDs []string) error
	ChangeGroupOwner(ctx context.Context, accountID, groupID, newOwnerUID string) error
	GetPendingGroupMembers(ctx context.Context, accountID, groupID string) ([]string, error)
	ReviewPendingMemberRequest(ctx context.Context, accountID, groupID string, memberUIDs []string, approve bool) error
	GetGroupBlockedMember(ctx context.Context, accountID, groupID string, page, count int) ([]string, error)
	AddGroupBlockedMember(ctx context.Context, accountID, groupID string, memberUIDs []string) error
	RemoveGroupBlockedMember(ctx context.Context, accountID, groupID string, memberUIDs []string) error
	EnableGroupLink(ctx context.Context, accountID, groupID string) (string, error)
	DisableGroupLink(ctx context.Context, accountID, groupID string) error
	GetGroupLinkDetail(ctx context.Context, accountID, groupID string) (GroupLinkInfo, error)
	GetGroupLinkInfo(ctx context.Context, accountID, inviteLink string) (GroupInfo, error)
	JoinGroupLink(ctx context.Context, accountID, inviteLink string) error
	GetGroupInviteBoxList(ctx context.Context, accountID string, page, count int) ([]GroupInviteBoxEntry, error)
	GetGroupInviteBoxInfo(ctx context.Context, accountID, groupID string) (GroupInviteBoxEntry, error)
	JoinGroupInviteBox(ctx context.Context, accountID, groupID string) error
	DeleteGroupInviteBox(ctx context.Context, accountID, groupID string) error
}

// BoardOps covers group/1-1 notes, polls, and reminders.
type BoardOps interface {
	GetBoardList(ctx context.Context, accountID, groupID string) ([]BoardItem, error)
	CreateNote(ctx context.Context, accountID, groupID, title string, pin bool) (string, error)
	EditNote(ctx context.Context, accountID, groupID, noteID, title string, pin bool) error
	CreatePoll(ctx context.Context, accountID, groupID, question string, options []string, multiChoice bool) (string, error)
	CreatePollWithOptions(ctx context.Context, accountID string, req CreatePollRequest) (string, error)
	GetPollDetail(ctx context.Context, accountID, pollID string) (PollDetail, error)
	VotePoll(ctx context.Context, accountID, pollID string, optionIDs []int) error
	AddPollOptions(ctx context.Context, accountID, pollID string, options []string) error
	LockPoll(ctx context.Context, accountID, pollID string) error
	SharePoll(ctx context.Context, accountID, pollID string) error
	CreateReminder(ctx context.Context, accountID, threadID, threadType, title string, startAt int64) (string, error)
	CreateReminderWithOptions(ctx context.Context, accountID string, req CreateReminderRequest) (string, error)
	EditReminder(ctx context.Context, accountID, threadID, threadType, reminderID, title string, startAt int64) error
	EditReminderWithOptions(ctx context.Context, accountID string, req EditReminderRequest) error
	RemoveReminder(ctx context.Context, accountID, threadID, threadType, reminderID string) error
	GetReminders(ctx context.Context, accountID, threadID, threadType string) ([]ReminderInfo, error)
	GetReminder(ctx context.Context, accountID, reminderID string) (ReminderInfo, error)
	GetReminderResponses(ctx context.Context, accountID, reminderID string) ([]ReminderResponseInfo, error)
	ListGroupPins(ctx context.Context, accountID, groupID string) ([]BoardItem, error)
	UnpinGroupMessage(ctx context.Context, accountID, groupID, boardID string) error
	CreateFriendPin(ctx context.Context, accountID string, req FriendPinInput) (string, error)
	UnpinFriendMessages(ctx context.Context, accountID, friendUID string, boardIDs []string) error
	ListPersonalTodos(ctx context.Context, accountID string) ([]PersonalTodoRecord, error)
	CreatePersonalTodo(ctx context.Context, accountID string, req PersonalTodoInput) (string, error)
	UpdatePersonalTodoStatus(ctx context.Context, accountID, todoID string, completed bool) error
	DeletePersonalTodo(ctx context.Context, accountID, todoID string) error
}

// ProfileOps covers own profile, avatars, 12 privacy settings, devices, presence, and language.
type ProfileOps interface {
	FetchAccountInfo(ctx context.Context, accountID string) (AccountProfile, error)
	UpdateProfile(ctx context.Context, accountID string, req UpdateProfileRequest) error
	UpdateProfileBio(ctx context.Context, accountID, bio string) error
	ChangeAccountAvatar(ctx context.Context, accountID string, imageBytes []byte) error
	GetAvatarList(ctx context.Context, accountID string, page, count int) ([]AvatarItem, error)
	GetAvatarUrlProfile(ctx context.Context, accountID, uid string) (string, error)
	GetFullAvatar(ctx context.Context, accountID, uid string) (string, error)
	ReuseAvatar(ctx context.Context, accountID, photoID string) error
	DeleteAvatar(ctx context.Context, accountID, photoID string) error
	GetSettings(ctx context.Context, accountID string) (ZaloSettings, error)
	UpdateSettings(ctx context.Context, accountID string, settings ZaloSettings) error
	GetListDevice(ctx context.Context, accountID string) ([]LinkedDevice, error)
	UpdateActiveStatus(ctx context.Context, accountID string, active bool) error
	UpdateLang(ctx context.Context, accountID, lang string) error
}

// BusinessOps covers Quick Messages, Bank Accounts, and zBusiness Auto-Reply + Catalogs.
type BusinessOps interface {
	GetQuickMessageList(ctx context.Context, accountID string) ([]QuickMessage, error)
	AddQuickMessage(ctx context.Context, accountID string, req QuickMessageRequest) (QuickMessage, error)
	UpdateQuickMessage(ctx context.Context, accountID, qmID string, req QuickMessageRequest) error
	RemoveQuickMessage(ctx context.Context, accountID, qmID string) error
	GetListBank(ctx context.Context, accountID string) ([]BankInfo, error)
	GetListBankAccount(ctx context.Context, accountID string) ([]BankAccount, error)
	CreateBankAccount(ctx context.Context, accountID string, req BankAccountRequest) (BankAccount, error)
	UpdateBankAccount(ctx context.Context, accountID, bankAccountID string, req BankAccountRequest) error
	DeleteBankAccount(ctx context.Context, accountID, bankAccountID string) error
	GetBizAccount(ctx context.Context, accountID string) (BizAccountInfo, error)
	GetAutoReplyList(ctx context.Context, accountID string) ([]AutoReplyRule, error)
	CreateAutoReply(ctx context.Context, accountID string, req AutoReplyRequest) (AutoReplyRule, error)
	UpdateAutoReply(ctx context.Context, accountID, id string, req AutoReplyRequest) error
	DeleteAutoReply(ctx context.Context, accountID, id string) error
	RegisterCatalog(ctx context.Context, accountID string) error
	GetCatalogList(ctx context.Context, accountID string, page, count int) ([]CatalogItem, error)
	CreateCatalog(ctx context.Context, accountID string, req CatalogRequest) (CatalogItem, error)
	UpdateCatalog(ctx context.Context, accountID, catalogID string, req CatalogRequest) error
	DeleteCatalog(ctx context.Context, accountID, catalogID string) error
	GetProductCatalogList(ctx context.Context, accountID, catalogID string, page, count int) ([]ProductCatalogItem, error)
	CreateProductCatalog(ctx context.Context, accountID string, req ProductRequest) (ProductCatalogItem, error)
	UpdateProductCatalog(ctx context.Context, accountID, productID string, req ProductRequest) error
	DeleteProductCatalog(ctx context.Context, accountID, productID, catalogID string) error
	UploadProductPhoto(ctx context.Context, accountID string, imageBytes []byte, fileName string) (string, error)
}
