package api

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strings"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

// QuickMessageItem describes a Zalo quick reply template triggered via `/keyword`.
type QuickMessageItem struct {
	ID      string         `json:"id"`
	Keyword string         `json:"keyword"`
	Title   string         `json:"title"`
	Media   map[string]any `json:"media,omitempty"`
	Version int64          `json:"version,omitempty"`
}

// QuickMessageInput specifies parameters to create or update a quick message.
type QuickMessageInput struct {
	Keyword string
	Title   string
	Media   map[string]any
}

// GetQuickMessageList fetches all quick messages for the account.
func (c *Client) GetQuickMessageList(ctx context.Context) ([]QuickMessageItem, error) {
	data, err := c.DoEncryptedGET(ctx, svcQuickMessage, "/api/quickmessage/list", map[string]any{
		paramVersion: 0,
		"lang":       0,
	})
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []QuickMessageItem{}, nil
	}
	var res struct {
		Items []struct {
			ID       wire.FlexibleString `json:"id"`
			Keyword  string              `json:"keyword"`
			Message  jsontext.Value      `json:"message"`
			TitleAlt string              `json:"title"`
			Media    map[string]any      `json:"media"`
		} `json:"items"`
		Version wire.FlexibleInt64 `json:"version"`
	}
	if err := json.Unmarshal(trimmed, &res); err != nil {
		return nil, err
	}
	out := make([]QuickMessageItem, len(res.Items))
	for i, it := range res.Items {
		title := it.TitleAlt
		if msgBytes := bytes.TrimSpace(it.Message); len(msgBytes) > 0 && !bytes.Equal(msgBytes, []byte("null")) {
			switch msgBytes[0] {
			case '"':
				var s string
				if json.Unmarshal(msgBytes, &s) == nil && s != "" {
					title = s
				}
			case '{':
				var obj struct {
					Title string `json:"title"`
				}
				if json.Unmarshal(msgBytes, &obj) == nil && obj.Title != "" {
					title = obj.Title
				}
			}
		}
		out[i] = QuickMessageItem{
			ID:      string(it.ID),
			Keyword: it.Keyword,
			Title:   title,
			Media:   it.Media,
			Version: int64(res.Version),
		}
	}
	return out, nil
}

// AddQuickMessage creates a new quick message template.
func (c *Client) AddQuickMessage(ctx context.Context, in QuickMessageInput) (QuickMessageItem, error) {
	if strings.TrimSpace(in.Keyword) == "" || strings.TrimSpace(in.Title) == "" {
		return QuickMessageItem{}, errors.New("keyword and title must not be empty")
	}
	data, err := c.DoClassEncryptedGET(ctx, svcQuickMessage, "/api/quickmessage/create", antiban.ClassWrite, map[string]any{
		paramKeyword: strings.TrimSpace(in.Keyword),
		paramMessage: map[string]any{
			paramTitle:  in.Title,
			paramParams: "",
		},
		paramMedia: in.Media,
		paramType:  0,
	})
	if err != nil {
		return QuickMessageItem{}, err
	}
	var res struct {
		ID      wire.FlexibleString `json:"id"`
		Version wire.FlexibleInt64  `json:"version"`
	}
	_ = json.Unmarshal(data, &res)
	return QuickMessageItem{
		ID:      string(res.ID),
		Keyword: strings.TrimSpace(in.Keyword),
		Title:   in.Title,
		Media:   in.Media,
		Version: int64(res.Version),
	}, nil
}

// UpdateQuickMessage updates an existing quick message template.
func (c *Client) UpdateQuickMessage(ctx context.Context, qmID string, in QuickMessageInput) error {
	if strings.TrimSpace(qmID) == "" || strings.TrimSpace(in.Keyword) == "" || strings.TrimSpace(in.Title) == "" {
		return errors.New("id, keyword, and title must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcQuickMessage, "/api/quickmessage/update", antiban.ClassWrite, map[string]any{
		"itemId":     qmID,
		paramKeyword: strings.TrimSpace(in.Keyword),
		paramMessage: map[string]any{
			paramTitle:  in.Title,
			paramParams: "",
		},
		paramMedia: in.Media,
		paramType:  0,
	})
	return err
}

// RemoveQuickMessage deletes a quick message template by ID.
func (c *Client) RemoveQuickMessage(ctx context.Context, qmID string) error {
	if strings.TrimSpace(qmID) == "" {
		return errors.New("id must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcQuickMessage, "/api/quickmessage/delete", antiban.ClassWrite, map[string]any{
		"itemIds": []string{qmID},
	})
	return err
}
