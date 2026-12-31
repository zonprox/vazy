// Package wire implements Personal Zalo binary WebSocket framing and isolated
// wire DTO adapters that quarantine external protocol quirks (such as server-side
// "setttings" typos and double-encoded JSON envelopes).
package wire

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	// WSHeaderLen is the fixed 4-byte binary WebSocket header size.
	WSHeaderLen = 4
	// DefaultWSVersion is the standard Personal Zalo WebSocket frame version.
	DefaultWSVersion uint8 = 1

	CmdCipherKey          uint16 = 1
	CmdHeartbeat          uint16 = 2
	CmdUserMsg            uint16 = 501
	CmdUserReceipt        uint16 = 502
	CmdUserUnreadCleared  uint16 = 504
	CmdOldUserMsgs        uint16 = 510
	CmdOldGroupMsgs       uint16 = 511
	CmdGroupMsg           uint16 = 521
	CmdGroupReceipt       uint16 = 522
	CmdGroupUnreadCleared uint16 = 524
	CmdUserE2EEMsg        uint16 = 551 // SignalCommands.MSG.RECEIVE_ONEONE (E2EE 1-1 push; same msgs[] shape as 501)
	CmdGroupE2EEMsg       uint16 = 552 // SignalCommands.MSG.RECEIVE_GROUP (E2EE group push; same groupMsgs[] shape as 521)
	CmdSyncV2Sync         uint16 = 590
	CmdSyncV2Ack          uint16 = 591
	CmdSyncV2Notify       uint16 = 592
	CmdNotice             uint16 = 601
	CmdTyping             uint16 = 602
	CmdReactionUser       uint16 = 610 // Historical 1-1 reactions (old_reactions)
	CmdReactionGroup      uint16 = 611 // Historical group reactions (old_reactions)
	CmdReactionAck        uint16 = 612 // Live reactions (reacts / reactGroups)
	CmdFriendsChanged     uint16 = 617 // Friend list / relationship delta notification
	CmdCloudSync          uint16 = 620 // Cloud / cross-device sync notification
	CmdDuplicateConn      uint16 = 3000
	CloseKickConn         int    = 3003
)

// ErrInvalidWSFrame indicates a malformed binary WebSocket frame.
var ErrInvalidWSFrame = errors.New("invalid binary WS frame")

// WSFrame represents a decoded 4-byte header + UTF-8 JSON body WebSocket frame.
type WSFrame struct {
	Version uint8
	Cmd     uint16
	SubCmd  uint8
	Body    []byte
}

// EncodeWSFrame encodes a WSFrame into [version:uint8][cmd:uint16 LE][subCmd:uint8][body].
// cmd is written strictly as a 16-bit little-endian integer at bytes [1:3] so high-byte
// commands (e.g., 501, 3000) never overwrite subCmd at byte [3].
func EncodeWSFrame(frame WSFrame) []byte {
	out := make([]byte, WSHeaderLen+len(frame.Body))
	out[0] = frame.Version
	binary.LittleEndian.PutUint16(out[1:3], frame.Cmd)
	out[3] = frame.SubCmd
	copy(out[WSHeaderLen:], frame.Body)
	return out
}

// DecodeWSFrame decodes a raw binary WebSocket frame into WSFrame.
func DecodeWSFrame(raw []byte) (WSFrame, error) {
	if len(raw) < WSHeaderLen {
		return WSFrame{}, fmt.Errorf("%w: frame length %d < %d", ErrInvalidWSFrame, len(raw), WSHeaderLen)
	}
	body := make([]byte, len(raw)-WSHeaderLen)
	copy(body, raw[WSHeaderLen:])
	return WSFrame{
		Version: raw[0],
		Cmd:     binary.LittleEndian.Uint16(raw[1:3]),
		SubCmd:  raw[3],
		Body:    body,
	}, nil
}
