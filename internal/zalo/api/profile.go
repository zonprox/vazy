package api

import (
	"context"
	"encoding/json/v2"
	"errors"
	"strings"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

// AccountProfile describes the authenticated Zalo account's own profile.
type AccountProfile struct {
	UID         string `json:"uid"`
	DisplayName string `json:"display_name"`
	ZaloName    string `json:"zalo_name"`
	AvatarURL   string `json:"avatar_url"`
	CoverURL    string `json:"cover_url,omitempty"`
	Phone       string `json:"phone,omitempty"`
	Gender      int    `json:"gender"` // 0=male, 1=female
	DOB         string `json:"dob,omitempty"`
	BioStatus   string `json:"bio_status,omitempty"`
	Username    string `json:"username,omitempty"`
}

// UpdateProfileInput specifies editable profile fields.
type UpdateProfileInput struct {
	Name   string
	DOB    string // YYYY-MM-DD
	Gender int    // 0=male, 1=female
}

// AvatarItem describes a past or current profile avatar entry.
type AvatarItem struct {
	PhotoID  string `json:"photo_id"`
	ThumbURL string `json:"thumb_url"`
	FullURL  string `json:"full_url"`
	IsActive bool   `json:"is_active,omitempty"`
}

// FetchAccountInfo retrieves the authenticated user's own Zalo profile.
func (c *Client) FetchAccountInfo(ctx context.Context) (AccountProfile, error) {
	data, err := c.DoEncryptedGET(ctx, svcProfile, "/api/social/profile/me-v2", map[string]any{
		paramAvatarSize: 240,
		paramLanguage:   c.sessionLang(),
	})
	if err != nil {
		return AccountProfile{}, err
	}
	var res struct {
		Profile struct {
			UID         wire.FlexibleString `json:"userId"`
			DisplayName string              `json:"displayName"`
			ZaloName    string              `json:"zaloName"`
			Avatar      string              `json:"avatar"`
			Cover       string              `json:"cover"`
			Phone       string              `json:"phoneNumber"`
			Gender      int                 `json:"gender"`
			DOB         string              `json:"sdob"`
			Status      string              `json:"status"`
			Username    string              `json:"username"`
		} `json:"profile"`
		UID         wire.FlexibleString `json:"userId"`
		DisplayName string              `json:"displayName"`
		ZaloName    string              `json:"zaloName"`
		Avatar      string              `json:"avatar"`
		Cover       string              `json:"cover"`
		Phone       string              `json:"phoneNumber"`
		Gender      int                 `json:"gender"`
		DOB         string              `json:"sdob"`
		Status      string              `json:"status"`
		Username    string              `json:"username"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return AccountProfile{}, err
	}
	if res.Profile.UID != "" || res.Profile.DisplayName != "" {
		return AccountProfile{
			UID:         string(res.Profile.UID),
			DisplayName: firstNonEmptyStr(res.Profile.DisplayName, res.Profile.ZaloName),
			ZaloName:    res.Profile.ZaloName,
			AvatarURL:   res.Profile.Avatar,
			CoverURL:    res.Profile.Cover,
			Phone:       res.Profile.Phone,
			Gender:      res.Profile.Gender,
			DOB:         res.Profile.DOB,
			BioStatus:   res.Profile.Status,
			Username:    res.Profile.Username,
		}, nil
	}
	return AccountProfile{
		UID:         string(res.UID),
		DisplayName: firstNonEmptyStr(res.DisplayName, res.ZaloName),
		ZaloName:    res.ZaloName,
		AvatarURL:   res.Avatar,
		CoverURL:    res.Cover,
		Phone:       res.Phone,
		Gender:      res.Gender,
		DOB:         res.DOB,
		BioStatus:   res.Status,
		Username:    res.Username,
	}, nil
}

// UpdateProfile updates display name, date of birth, and gender.
func (c *Client) UpdateProfile(ctx context.Context, in UpdateProfileInput) error {
	if strings.TrimSpace(in.Name) == "" {
		return errors.New("profile name must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcProfile, "/api/social/profile/update", antiban.ClassWrite, "", map[string]any{
		"profile": map[string]any{
			paramName: in.Name,
			"dob":     in.DOB,
			"gender":  in.Gender,
		},
		paramLanguage: c.sessionLang(),
	})
	return err
}

// UpdateProfileBio updates the account's bio/status text.
func (c *Client) UpdateProfileBio(ctx context.Context, bio string) error {
	_, err := c.DoClassEncryptedPOST(ctx, svcProfile, "/api/social/profile/status", antiban.ClassWrite, "", map[string]any{
		paramStatus: bio,
	})
	return err
}

// ChangeAccountAvatar validates and uploads a new profile avatar (<=10 MiB, JPEG/PNG/WebP, 16..8192px).
func (c *Client) ChangeAccountAvatar(ctx context.Context, imageBytes []byte) error {
	w, h, mimeType, err := ValidateImageUpload(imageBytes, DefaultMaxImageUploadBytes, DefaultMinImageDim, DefaultMaxImageDim)
	if err != nil {
		return err
	}
	ext := extJPG
	switch mimeType {
	case mimeImagePNG:
		ext = extPNG
	case mimeImageWebP:
		ext = extWebP
	}
	_, err = c.doMultipartUploadWithQuery(
		ctx,
		svcProfile,
		"/api/social/profile/changeavatar",
		"fileContent",
		"avatar"+ext,
		imageBytes,
		map[string]string{},
		map[string]any{
			"avatarSize":  240,
			paramClientID: newClientID(),
			paramWidth:    w,
			paramHeight:   h,
			paramLanguage: c.sessionLang(),
		},
	)
	return err
}

// GetAvatarList lists previously uploaded profile avatars.
func (c *Client) GetAvatarList(ctx context.Context, page, count int) ([]AvatarItem, error) {
	if page <= 0 {
		page = 1
	}
	if count <= 0 {
		count = 20
	}
	data, err := c.DoEncryptedGET(ctx, svcProfile, "/api/social/avatar-list", map[string]any{
		paramPage:  page,
		paramCount: count,
		"albumId":  "0",
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Photos []struct {
			PhotoID  wire.FlexibleString `json:"photoId"`
			ThumbURL string              `json:"thumbnail"`
			FullURL  string              `json:"url"`
			IsActive int                 `json:"isActive"`
		} `json:"photos"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]AvatarItem, len(res.Photos))
	for i, p := range res.Photos {
		out[i] = AvatarItem{
			PhotoID:  string(p.PhotoID),
			ThumbURL: p.ThumbURL,
			FullURL:  firstNonEmptyStr(p.FullURL, p.ThumbURL),
			IsActive: p.IsActive == 1,
		}
	}
	return out, nil
}

// GetAvatarUrlProfile fetches the avatar URL for a target user UID.
func (c *Client) GetAvatarUrlProfile(ctx context.Context, uid string) (string, error) {
	if strings.TrimSpace(uid) == "" {
		return "", errors.New("uid must not be empty")
	}
	data, err := c.DoEncryptedGET(ctx, svcProfile, "/api/social/profile/avatar-url", map[string]any{
		"friend_ids":    []string{uid},
		paramAvatarSize: 240,
		"srcReq":        -1,
	})
	if err != nil {
		return "", err
	}
	var res struct {
		Avatar string `json:"avatar"`
		URL    string `json:"url"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return "", err
	}
	return firstNonEmptyStr(res.Avatar, res.URL), nil
}

// GetFullAvatar fetches the full-resolution avatar URL for uid.
func (c *Client) GetFullAvatar(ctx context.Context, uid string) (string, error) {
	if strings.TrimSpace(uid) == "" {
		return "", errors.New("uid must not be empty")
	}
	data, err := c.DoEncryptedGET(ctx, svcProfile, "/api/social/profile/avatar", map[string]any{
		paramFID: uid,
	})
	if err != nil {
		return "", err
	}
	var res struct {
		FullAvt string `json:"fullAvt"`
		Avatar  string `json:"avatar"`
		URL     string `json:"url"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return "", err
	}
	return firstNonEmptyStr(res.FullAvt, res.URL, res.Avatar), nil
}

// ReuseAvatar restores a previously uploaded avatar by photoID.
func (c *Client) ReuseAvatar(ctx context.Context, photoID string) error {
	if strings.TrimSpace(photoID) == "" {
		return errors.New("photo_id must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcProfile, "/api/social/reuse-avatar", antiban.ClassWrite, map[string]any{
		"photoId":      photoID,
		"isPostSocial": 0,
	})
	return err
}

// DeleteAvatar removes a previously uploaded avatar photo by photoID.
func (c *Client) DeleteAvatar(ctx context.Context, photoID string) error {
	if strings.TrimSpace(photoID) == "" {
		return errors.New("photo_id must not be empty")
	}
	delJSON, err := json.Marshal([]map[string]string{{"photoId": photoID}})
	if err != nil {
		return err
	}
	_, err = c.DoClassEncryptedGET(ctx, svcProfile, "/api/social/del-avatars", antiban.ClassWrite, map[string]any{
		"delPhotos": string(delJSON),
	})
	return err
}
