package api

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"

	"vazy/internal/zalo/wire"
)

// LabelRecord describes a Personal Zalo conversation label.
type LabelRecord struct {
	ID            string   `json:"id"`
	Text          string   `json:"text"`
	TextKey       string   `json:"textKey,omitempty"`
	Color         string   `json:"color"`
	Emoji         string   `json:"emoji,omitempty"`
	Offset        int      `json:"offset,omitempty"`
	Conversations []string `json:"conversations,omitempty"`
}

type labelRecordWire struct {
	ID            wire.FlexibleString   `json:"id"`
	Text          string                `json:"text"`
	TextKey       string                `json:"textKey,omitempty"`
	Color         wire.FlexibleString   `json:"color"`
	Emoji         string                `json:"emoji,omitempty"`
	Offset        wire.FlexibleInt64    `json:"offset,omitempty"`
	Conversations []wire.FlexibleString `json:"conversations,omitempty"`
}

func decodeLabelRecords(raw []byte) ([]LabelRecord, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte(`""`)) {
		return nil, nil
	}
	var wireList []labelRecordWire
	if err := json.Unmarshal(trimmed, &wireList); err != nil {
		return nil, err
	}
	out := make([]LabelRecord, len(wireList))
	for i, w := range wireList {
		convs := make([]string, len(w.Conversations))
		for j, c := range w.Conversations {
			convs[j] = string(c)
		}
		out[i] = LabelRecord{
			ID:            string(w.ID),
			Text:          w.Text,
			TextKey:       w.TextKey,
			Color:         string(w.Color),
			Emoji:         w.Emoji,
			Offset:        int(w.Offset),
			Conversations: convs,
		}
	}
	return out, nil
}

// LabelState captures conversation labels alongside their monotonic version counter.
type LabelState struct {
	Labels  []LabelRecord `json:"labelData"`
	Version int64         `json:"version"`
}

// GetLabels fetches the account's conversation labels (/api/convlabel/get).
func (c *Client) GetLabels(ctx context.Context) ([]LabelRecord, error) {
	state, err := c.GetLabelState(ctx)
	if err != nil {
		return nil, err
	}
	return state.Labels, nil
}

// GetLabelState fetches conversation labels and their monotonic version via label[0] /api/convlabel/get.
func (c *Client) GetLabelState(ctx context.Context) (LabelState, error) {
	data, err := c.DoEncryptedGET(ctx, svcLabel, "/api/convlabel/get", nil)
	if err != nil {
		return LabelState{}, err
	}

	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return LabelState{}, nil
	}

	var res struct {
		LabelData jsonRawOrString    `json:"labelData"`
		Version   wire.FlexibleInt64 `json:"version"`
	}
	unmarshalErr := json.Unmarshal(trimmed, &res)
	if unmarshalErr == nil && len(bytes.TrimSpace(res.LabelData)) > 0 {
		labels, lErr := decodeLabelRecords(res.LabelData)
		if lErr != nil {
			return LabelState{}, lErr
		}
		return LabelState{Labels: labels, Version: int64(res.Version)}, nil
	}

	if direct, lErr := decodeLabelRecords(trimmed); lErr == nil {
		return LabelState{Labels: direct}, nil
	}
	if unmarshalErr != nil {
		return LabelState{}, unmarshalErr
	}
	return LabelState{Version: int64(res.Version)}, nil
}

// UpdateLabels updates the account's conversation label definitions via label[0] /api/convlabel/update.
func (c *Client) UpdateLabels(ctx context.Context, labels []LabelRecord) error {
	return c.UpdateLabelState(ctx, LabelState{Labels: labels})
}

// UpdateLabelState updates conversation labels preserving monotonic version and nested JSON string labelData.
func (c *Client) UpdateLabelState(ctx context.Context, state LabelState) error {
	labelsJSON, err := json.Marshal(state.Labels)
	if err != nil {
		return err
	}
	_, err = c.DoEncryptedPOST(ctx, svcLabel, "/api/convlabel/update", map[string]any{
		"labelData":  string(labelsJSON),
		paramVersion: state.Version,
	})
	return err
}

// jsonRawOrString unmarshals either a JSON array/object or a JSON-encoded string containing JSON.
type jsonRawOrString []byte

func (j *jsonRawOrString) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var raw jsontext.Value
	if err := json.UnmarshalDecode(dec, &raw); err != nil {
		return err
	}
	if len(raw) > 0 && raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			*j = []byte(s)
			return nil
		}
	}
	*j = append((*j)[:0], raw...)
	return nil
}
