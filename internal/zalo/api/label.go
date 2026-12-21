package api

import (
	"context"
	"encoding/json/v2"
)

// LabelRecord describes a Personal Zalo conversation label.
type LabelRecord struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Color string `json:"color"`
}

// GetLabels fetches the account's conversation labels.
func (c *Client) GetLabels(ctx context.Context) ([]LabelRecord, error) {
	data, err := c.DoEncryptedGET(ctx, svcLabel, "/api/conv/label/get", nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Labels []LabelRecord `json:"labelData"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		var list []LabelRecord
		if lErr := json.Unmarshal(data, &list); lErr == nil {
			return list, nil
		}
		return nil, err
	}
	return res.Labels, nil
}

// UpdateLabels updates the account's conversation label definitions.
func (c *Client) UpdateLabels(ctx context.Context, labels []LabelRecord) error {
	_, err := c.DoEncryptedPOST(ctx, svcLabel, "/api/conv/label/update", map[string]any{
		"labelData": labels,
	})
	return err
}
