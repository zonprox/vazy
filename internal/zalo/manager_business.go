package zalo

import (
	"context"
	"encoding/json/v2"

	"vazy/internal/zalo/api"
)

func (m *Manager) GetQuickMessageList(ctx context.Context, accountID string) ([]QuickMessage, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetQuickMessageList(ctx)
	if err != nil {
		return nil, err
	}
	now := m.currentTime().Unix()
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_quick_messages WHERE account_id = ?`, accountID)
	out := make([]QuickMessage, len(recs))
	for i, r := range recs {
		out[i] = QuickMessage{
			ID:      r.ID,
			Keyword: r.Keyword,
			Title:   r.Title,
			Media:   r.Media,
			Version: r.Version,
		}
		m.upsertQuickMessageDB(ctx, accountID, out[i], now)
	}
	m.db.MarkDirty()
	return out, nil
}

func (m *Manager) AddQuickMessage(ctx context.Context, accountID string, req QuickMessageRequest) (QuickMessage, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return QuickMessage{}, err
	}
	r, err := cli.AddQuickMessage(ctx, api.QuickMessageInput{
		Keyword: req.Keyword,
		Title:   req.Title,
		Media:   req.Media,
	})
	if err != nil {
		return QuickMessage{}, err
	}
	qm := QuickMessage{
		ID:      r.ID,
		Keyword: r.Keyword,
		Title:   r.Title,
		Media:   r.Media,
		Version: r.Version,
	}
	if qm.ID != "" {
		m.upsertQuickMessageDB(ctx, accountID, qm, m.currentTime().Unix())
		m.db.MarkDirty()
	}
	return qm, nil
}

func (m *Manager) UpdateQuickMessage(ctx context.Context, accountID, qmID string, req QuickMessageRequest) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.UpdateQuickMessage(ctx, qmID, api.QuickMessageInput{
		Keyword: req.Keyword,
		Title:   req.Title,
		Media:   req.Media,
	}); err != nil {
		return err
	}
	m.upsertQuickMessageDB(ctx, accountID, QuickMessage{
		ID:      qmID,
		Keyword: req.Keyword,
		Title:   req.Title,
		Media:   req.Media,
	}, m.currentTime().Unix())
	m.db.MarkDirty()
	return nil
}

func (m *Manager) RemoveQuickMessage(ctx context.Context, accountID, qmID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.RemoveQuickMessage(ctx, qmID); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_quick_messages WHERE account_id = ? AND qm_id = ?`, accountID, qmID)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) GetListBank(ctx context.Context, accountID string) ([]BankInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetListBank(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]BankInfo, len(recs))
	for i, r := range recs {
		out[i] = BankInfo{
			BIN:       r.BIN,
			Code:      r.Code,
			Name:      r.Name,
			ShortName: r.ShortName,
			LogoURL:   r.LogoURL,
		}
	}
	return out, nil
}

func (m *Manager) GetListBankAccount(ctx context.Context, accountID string) ([]BankAccount, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetListBankAccount(ctx)
	if err != nil {
		return nil, err
	}
	now := m.currentTime().Unix()
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_bank_accounts WHERE account_id = ?`, accountID)
	out := make([]BankAccount, len(recs))
	for i, r := range recs {
		out[i] = BankAccount{
			ID:         r.ID,
			BIN:        r.BIN,
			BankName:   r.BankName,
			BankNumber: r.BankNumber,
			HolderName: r.HolderName,
			IsDefault:  r.IsDefault,
		}
		m.upsertBankAccountDB(ctx, accountID, out[i], now)
	}
	m.db.MarkDirty()
	return out, nil
}

func (m *Manager) CreateBankAccount(ctx context.Context, accountID string, req BankAccountRequest) (BankAccount, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return BankAccount{}, err
	}
	r, err := cli.CreateBankAccount(ctx, api.BankAccountInput{
		BIN:        req.BIN,
		BankName:   req.BankName,
		BankNumber: req.BankNumber,
		HolderName: req.HolderName,
		IsDefault:  req.IsDefault,
	})
	if err != nil {
		return BankAccount{}, err
	}
	acc := BankAccount{
		ID:         r.ID,
		BIN:        r.BIN,
		BankName:   r.BankName,
		BankNumber: r.BankNumber,
		HolderName: r.HolderName,
		IsDefault:  r.IsDefault,
	}
	if acc.ID != "" {
		m.upsertBankAccountDB(ctx, accountID, acc, m.currentTime().Unix())
		m.db.MarkDirty()
	}
	return acc, nil
}

func (m *Manager) UpdateBankAccount(ctx context.Context, accountID, bankAccountID string, req BankAccountRequest) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.UpdateBankAccount(ctx, bankAccountID, api.BankAccountInput{
		BIN:        req.BIN,
		BankName:   req.BankName,
		BankNumber: req.BankNumber,
		HolderName: req.HolderName,
		IsDefault:  req.IsDefault,
	}); err != nil {
		return err
	}
	m.upsertBankAccountDB(ctx, accountID, BankAccount{
		ID:         bankAccountID,
		BIN:        req.BIN,
		BankName:   req.BankName,
		BankNumber: req.BankNumber,
		HolderName: req.HolderName,
		IsDefault:  req.IsDefault,
	}, m.currentTime().Unix())
	m.db.MarkDirty()
	return nil
}

func (m *Manager) DeleteBankAccount(ctx context.Context, accountID, bankAccountID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.DeleteBankAccount(ctx, bankAccountID); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_bank_accounts WHERE account_id = ? AND bank_account_id = ?`, accountID, bankAccountID)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) GetBizAccount(ctx context.Context, accountID string) (BizAccountInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return BizAccountInfo{}, err
	}
	b, err := cli.GetBizAccount(ctx)
	if err != nil {
		return BizAccountInfo{}, err
	}
	out := BizAccountInfo{
		IsBusiness:  b.IsBusiness,
		PackageID:   b.PackageID,
		PackageName: b.PackageName,
		ExpireAt:    b.ExpireAt,
		Details:     b.Details,
	}
	if raw, mErr := json.Marshal(out); mErr == nil {
		_, _ = m.db.SQL().ExecContext(ctx, `
			INSERT INTO zalo_account_state (account_id, is_business, biz_pkg_json, updated_at)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(account_id) DO UPDATE SET
				is_business = excluded.is_business,
				biz_pkg_json = excluded.biz_pkg_json,
				updated_at = excluded.updated_at
		`, accountID, boolToInt(out.IsBusiness), string(raw), m.currentTime().Unix())
		m.db.MarkDirty()
	}
	return out, nil
}

func (m *Manager) GetAutoReplyList(ctx context.Context, accountID string) ([]AutoReplyRule, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetAutoReplyList(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AutoReplyRule, len(recs))
	for i, r := range recs {
		out[i] = AutoReplyRule{
			ID:        r.ID,
			Content:   r.Content,
			Enable:    r.Enable,
			StartTime: r.StartTime,
			EndTime:   r.EndTime,
			Scope:     r.Scope,
			UIDs:      r.UIDs,
		}
	}
	if raw, mErr := json.Marshal(out); mErr == nil {
		_, _ = m.db.SQL().ExecContext(ctx, `
			INSERT INTO zalo_account_state (account_id, auto_replies_json, updated_at)
			VALUES (?, ?, ?)
			ON CONFLICT(account_id) DO UPDATE SET auto_replies_json = excluded.auto_replies_json, updated_at = excluded.updated_at
		`, accountID, string(raw), m.currentTime().Unix())
		m.db.MarkDirty()
	}
	return out, nil
}

func (m *Manager) CreateAutoReply(ctx context.Context, accountID string, req AutoReplyRequest) (AutoReplyRule, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return AutoReplyRule{}, err
	}
	r, err := cli.CreateAutoReply(ctx, api.AutoReplyInput{
		Content:   req.Content,
		Enable:    req.Enable,
		StartTime: req.StartTime,
		EndTime:   req.EndTime,
		Scope:     req.Scope,
		UIDs:      req.UIDs,
	})
	if err != nil {
		return AutoReplyRule{}, err
	}
	return AutoReplyRule{
		ID:        r.ID,
		Content:   r.Content,
		Enable:    r.Enable,
		StartTime: r.StartTime,
		EndTime:   r.EndTime,
		Scope:     r.Scope,
		UIDs:      r.UIDs,
	}, nil
}

func (m *Manager) UpdateAutoReply(ctx context.Context, accountID, id string, req AutoReplyRequest) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.UpdateAutoReply(ctx, id, api.AutoReplyInput{
		Content:   req.Content,
		Enable:    req.Enable,
		StartTime: req.StartTime,
		EndTime:   req.EndTime,
		Scope:     req.Scope,
		UIDs:      req.UIDs,
	})
}

func (m *Manager) DeleteAutoReply(ctx context.Context, accountID, id string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.DeleteAutoReply(ctx, id)
}

func (m *Manager) RegisterCatalog(ctx context.Context, accountID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.RegisterCatalog(ctx)
}

func (m *Manager) GetCatalogList(ctx context.Context, accountID string, page, count int) ([]CatalogItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetCatalogList(ctx, page, count)
	if err != nil {
		return nil, err
	}
	out := make([]CatalogItem, len(recs))
	for i, r := range recs {
		out[i] = CatalogItem{
			ID:          r.ID,
			Name:        r.Name,
			Description: r.Description,
			TotalItems:  r.TotalItems,
		}
	}
	if raw, mErr := json.Marshal(out); mErr == nil {
		_, _ = m.db.SQL().ExecContext(ctx, `
			INSERT INTO zalo_account_state (account_id, catalogs_json, updated_at)
			VALUES (?, ?, ?)
			ON CONFLICT(account_id) DO UPDATE SET catalogs_json = excluded.catalogs_json, updated_at = excluded.updated_at
		`, accountID, string(raw), m.currentTime().Unix())
		m.db.MarkDirty()
	}
	return out, nil
}

func (m *Manager) CreateCatalog(ctx context.Context, accountID string, req CatalogRequest) (CatalogItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return CatalogItem{}, err
	}
	r, err := cli.CreateCatalog(ctx, api.CatalogInput{
		Name:        req.Name,
		Description: req.Description,
	})
	if err != nil {
		return CatalogItem{}, err
	}
	return CatalogItem{
		ID:          r.ID,
		Name:        r.Name,
		Description: r.Description,
		TotalItems:  r.TotalItems,
	}, nil
}

func (m *Manager) UpdateCatalog(ctx context.Context, accountID, catalogID string, req CatalogRequest) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.UpdateCatalog(ctx, catalogID, api.CatalogInput{
		Name:        req.Name,
		Description: req.Description,
	})
}

func (m *Manager) DeleteCatalog(ctx context.Context, accountID, catalogID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.DeleteCatalog(ctx, catalogID)
}

func (m *Manager) GetProductCatalogList(ctx context.Context, accountID, catalogID string, page, count int) ([]ProductCatalogItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetProductCatalogList(ctx, catalogID, page, count)
	if err != nil {
		return nil, err
	}
	out := make([]ProductCatalogItem, len(recs))
	for i, r := range recs {
		out[i] = ProductCatalogItem{
			ID:          r.ID,
			CatalogID:   r.CatalogID,
			Name:        r.Name,
			Price:       r.Price,
			Description: r.Description,
			Photos:      r.Photos,
		}
	}
	return out, nil
}

func (m *Manager) CreateProductCatalog(ctx context.Context, accountID string, req ProductRequest) (ProductCatalogItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return ProductCatalogItem{}, err
	}
	r, err := cli.CreateProductCatalog(ctx, api.ProductInput{
		CatalogID:   req.CatalogID,
		Name:        req.Name,
		Price:       req.Price,
		Description: req.Description,
		Photos:      req.Photos,
	})
	if err != nil {
		return ProductCatalogItem{}, err
	}
	return ProductCatalogItem{
		ID:          r.ID,
		CatalogID:   r.CatalogID,
		Name:        r.Name,
		Price:       r.Price,
		Description: r.Description,
		Photos:      r.Photos,
	}, nil
}

func (m *Manager) UpdateProductCatalog(ctx context.Context, accountID, productID string, req ProductRequest) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.UpdateProductCatalog(ctx, productID, api.ProductInput{
		CatalogID:   req.CatalogID,
		Name:        req.Name,
		Price:       req.Price,
		Description: req.Description,
		Photos:      req.Photos,
	})
}

func (m *Manager) DeleteProductCatalog(ctx context.Context, accountID, productID, catalogID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.DeleteProductCatalog(ctx, productID, catalogID)
}

func (m *Manager) UploadProductPhoto(ctx context.Context, accountID string, imageBytes []byte, fileName string) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	return cli.UploadProductPhoto(ctx, imageBytes, fileName)
}

func (m *Manager) upsertQuickMessageDB(ctx context.Context, accountID string, qm QuickMessage, now int64) {
	if accountID == "" || qm.ID == "" {
		return
	}
	mediaJSON := "{}"
	if len(qm.Media) > 0 {
		if b, err := json.Marshal(qm.Media); err == nil {
			mediaJSON = string(b)
		}
	}
	_, _ = m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_quick_messages (account_id, qm_id, keyword, title, media_json, version, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id, qm_id) DO UPDATE SET
			keyword = excluded.keyword,
			title = excluded.title,
			media_json = excluded.media_json,
			version = excluded.version,
			updated_at = excluded.updated_at
	`, accountID, qm.ID, qm.Keyword, qm.Title, mediaJSON, qm.Version, now)
}

func (m *Manager) upsertBankAccountDB(ctx context.Context, accountID string, acc BankAccount, now int64) {
	if accountID == "" || acc.ID == "" {
		return
	}
	_, _ = m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_bank_accounts (account_id, bank_account_id, bin, bank_name, bank_number, holder_name, is_default, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id, bank_account_id) DO UPDATE SET
			bin = excluded.bin,
			bank_name = excluded.bank_name,
			bank_number = excluded.bank_number,
			holder_name = excluded.holder_name,
			is_default = excluded.is_default,
			updated_at = excluded.updated_at
	`, accountID, acc.ID, acc.BIN, acc.BankName, acc.BankNumber, acc.HolderName, boolToInt(acc.IsDefault), now)
}
