package zalo

import (
	"context"
	"encoding/json/v2"

	"vazy/internal/zalo/api"
)

func (m *Manager) FetchAccountInfo(ctx context.Context, accountID string) (AccountProfile, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return AccountProfile{}, err
	}
	p, err := cli.FetchAccountInfo(ctx)
	if err != nil {
		return AccountProfile{}, err
	}
	if p.DisplayName != "" || p.AvatarURL != "" {
		_, _ = m.db.SQL().ExecContext(ctx, `
			UPDATE zalo_accounts
			SET display_name = CASE WHEN ? != '' THEN ? ELSE display_name END,
			    avatar_url = CASE WHEN ? != '' THEN ? ELSE avatar_url END,
			    updated_at = ?
			WHERE id = ?
		`, p.DisplayName, p.DisplayName, p.AvatarURL, p.AvatarURL, m.currentTime().Unix(), accountID)
		m.db.MarkDirty()
	}
	return AccountProfile{
		UID:         p.UID,
		DisplayName: p.DisplayName,
		ZaloName:    p.ZaloName,
		AvatarURL:   p.AvatarURL,
		CoverURL:    p.CoverURL,
		Phone:       p.Phone,
		Gender:      p.Gender,
		DOB:         p.DOB,
		BioStatus:   p.BioStatus,
		Username:    p.Username,
	}, nil
}

func (m *Manager) UpdateProfile(ctx context.Context, accountID string, req UpdateProfileRequest) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.UpdateProfile(ctx, api.UpdateProfileInput{
		Name:   req.Name,
		DOB:    req.DOB,
		Gender: req.Gender,
	}); err != nil {
		return err
	}
	if req.Name != "" {
		_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_accounts SET display_name = ?, updated_at = ? WHERE id = ?`, req.Name, m.currentTime().Unix(), accountID)
		m.db.MarkDirty()
	}
	return nil
}

func (m *Manager) UpdateProfileBio(ctx context.Context, accountID, bio string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.UpdateProfileBio(ctx, bio)
}

func (m *Manager) ChangeAccountAvatar(ctx context.Context, accountID string, imageBytes []byte) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.ChangeAccountAvatar(ctx, imageBytes)
}

func (m *Manager) GetAvatarList(ctx context.Context, accountID string, page, count int) ([]AvatarItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetAvatarList(ctx, page, count)
	if err != nil {
		return nil, err
	}
	out := make([]AvatarItem, len(recs))
	for i, r := range recs {
		out[i] = AvatarItem{
			PhotoID:  r.PhotoID,
			ThumbURL: r.ThumbURL,
			FullURL:  r.FullURL,
			IsActive: r.IsActive,
		}
	}
	return out, nil
}

func (m *Manager) GetAvatarUrlProfile(ctx context.Context, accountID, uid string) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	return cli.GetAvatarUrlProfile(ctx, uid)
}

func (m *Manager) GetFullAvatar(ctx context.Context, accountID, uid string) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	return cli.GetFullAvatar(ctx, uid)
}

func (m *Manager) ReuseAvatar(ctx context.Context, accountID, photoID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.ReuseAvatar(ctx, photoID)
}

func (m *Manager) DeleteAvatar(ctx context.Context, accountID, photoID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.DeleteAvatar(ctx, photoID)
}

func (m *Manager) GetSettings(ctx context.Context, accountID string) (ZaloSettings, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return ZaloSettings{}, err
	}
	s, err := cli.GetSettings(ctx)
	if err != nil {
		return ZaloSettings{}, err
	}
	out := ZaloSettings{
		ViewBirthday:        s.ViewBirthday,
		ShowOnlineStatus:    s.ShowOnlineStatus,
		DisplaySeenStatus:   s.DisplaySeenStatus,
		AcceptStrangerMsg:   s.AcceptStrangerMsg,
		AcceptStrangerCall:  s.AcceptStrangerCall,
		AddFriendViaPhone:   s.AddFriendViaPhone,
		AddFriendViaQR:      s.AddFriendViaQR,
		AddFriendViaGroup:   s.AddFriendViaGroup,
		AddFriendViaContact: s.AddFriendViaContact,
		ShowSuggestFriend:   s.ShowSuggestFriend,
		ArchivedChatStatus:  s.ArchivedChatStatus,
		EnableQuickMessage:  s.EnableQuickMessage,
	}
	if raw, mErr := json.Marshal(out); mErr == nil {
		_, _ = m.db.SQL().ExecContext(ctx, `
			INSERT INTO zalo_account_state (account_id, zalo_settings_json, updated_at)
			VALUES (?, ?, ?)
			ON CONFLICT(account_id) DO UPDATE SET zalo_settings_json = excluded.zalo_settings_json, updated_at = excluded.updated_at
		`, accountID, string(raw), m.currentTime().Unix())
		m.db.MarkDirty()
	}
	return out, nil
}

func (m *Manager) UpdateSettings(ctx context.Context, accountID string, settings ZaloSettings) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.UpdateSettings(ctx, api.ZaloSettings{
		ViewBirthday:        settings.ViewBirthday,
		ShowOnlineStatus:    settings.ShowOnlineStatus,
		DisplaySeenStatus:   settings.DisplaySeenStatus,
		AcceptStrangerMsg:   settings.AcceptStrangerMsg,
		AcceptStrangerCall:  settings.AcceptStrangerCall,
		AddFriendViaPhone:   settings.AddFriendViaPhone,
		AddFriendViaQR:      settings.AddFriendViaQR,
		AddFriendViaGroup:   settings.AddFriendViaGroup,
		AddFriendViaContact: settings.AddFriendViaContact,
		ShowSuggestFriend:   settings.ShowSuggestFriend,
		ArchivedChatStatus:  settings.ArchivedChatStatus,
		EnableQuickMessage:  settings.EnableQuickMessage,
	}); err != nil {
		return err
	}
	if raw, mErr := json.Marshal(settings); mErr == nil {
		_, _ = m.db.SQL().ExecContext(ctx, `
			INSERT INTO zalo_account_state (account_id, zalo_settings_json, updated_at)
			VALUES (?, ?, ?)
			ON CONFLICT(account_id) DO UPDATE SET zalo_settings_json = excluded.zalo_settings_json, updated_at = excluded.updated_at
		`, accountID, string(raw), m.currentTime().Unix())
		m.db.MarkDirty()
	}
	return nil
}

func (m *Manager) GetListDevice(ctx context.Context, accountID string) ([]LinkedDevice, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetListDevice(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]LinkedDevice, len(recs))
	for i, r := range recs {
		out[i] = LinkedDevice{
			DeviceID:   r.DeviceID,
			DeviceName: r.DeviceName,
			Platform:   r.Platform,
			LastActive: r.LastActive,
			IsCurrent:  r.IsCurrent,
		}
	}
	if raw, mErr := json.Marshal(out); mErr == nil {
		_, _ = m.db.SQL().ExecContext(ctx, `
			INSERT INTO zalo_account_state (account_id, linked_devices_json, updated_at)
			VALUES (?, ?, ?)
			ON CONFLICT(account_id) DO UPDATE SET linked_devices_json = excluded.linked_devices_json, updated_at = excluded.updated_at
		`, accountID, string(raw), m.currentTime().Unix())
		m.db.MarkDirty()
	}
	return out, nil
}

func (m *Manager) UpdateActiveStatus(ctx context.Context, accountID string, active bool) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.UpdateActiveStatus(ctx, active)
}

func (m *Manager) UpdateLang(ctx context.Context, accountID, lang string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.UpdateLang(ctx, lang)
}
