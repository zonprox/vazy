package api

import (
	"context"
	"encoding/json/v2"
	"errors"
	"path/filepath"
	"strings"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

// BizAccountInfo describes the zBusiness subscription status of a Zalo account.
type BizAccountInfo struct {
	IsBusiness  bool           `json:"is_business"`
	PackageID   string         `json:"package_id,omitempty"`
	PackageName string         `json:"package_name,omitempty"`
	ExpireAt    int64          `json:"expire_at,omitempty"`
	Details     map[string]any `json:"details,omitempty"`
}

// AutoReplyItem describes a zBusiness auto-reply rule.
type AutoReplyItem struct {
	ID        string   `json:"id"`
	Content   string   `json:"content"`
	Enable    bool     `json:"enable"`
	StartTime int64    `json:"start_time"`
	EndTime   int64    `json:"end_time"`
	Scope     int      `json:"scope"`
	UIDs      []string `json:"uids,omitempty"`
}

// AutoReplyInput specifies fields to create or update a zBusiness auto-reply rule.
type AutoReplyInput struct {
	Content   string
	Enable    bool
	StartTime int64
	EndTime   int64
	Scope     int
	UIDs      []string
}

// CatalogItem describes a zBusiness product catalog.
type CatalogItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	TotalItems  int    `json:"total_items,omitempty"`
}

// CatalogInput specifies fields to create or update a zBusiness catalog.
type CatalogInput struct {
	Name        string
	Description string
}

// ProductCatalogItem describes a product inside a zBusiness catalog.
type ProductCatalogItem struct {
	ID          string   `json:"id"`
	CatalogID   string   `json:"catalog_id"`
	Name        string   `json:"name"`
	Price       string   `json:"price"`
	Description string   `json:"description,omitempty"`
	Photos      []string `json:"photos,omitempty"`
}

// ProductInput specifies fields to create or update a zBusiness catalog product.
type ProductInput struct {
	CatalogID   string
	Name        string
	Price       string
	Description string
	Photos      []string
}

// GetBizAccount retrieves the account's zBusiness package status.
func (c *Client) GetBizAccount(ctx context.Context) (BizAccountInfo, error) {
	sess := c.Session()
	data, err := c.DoEncryptedPOST(ctx, svcProfile, "/api/social/friend/get-bizacc", map[string]any{
		paramFID: sess.UID,
	})
	if err != nil {
		return BizAccountInfo{}, err
	}
	var res struct {
		IsBiz       int                 `json:"isBiz"`
		Biz         map[string]any      `json:"biz"`
		BizPkg      map[string]any      `json:"bizPkg"`
		PackageID   wire.FlexibleString `json:"pkgId"`
		PackageName string              `json:"pkgName"`
		ExpireAt    wire.FlexibleInt64  `json:"expireTime"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return BizAccountInfo{}, err
	}
	details := res.BizPkg
	if len(details) == 0 {
		details = res.Biz
	}
	isBiz := res.IsBiz == 1 || res.PackageID != "" || len(details) > 0
	return BizAccountInfo{
		IsBusiness:  isBiz,
		PackageID:   string(res.PackageID),
		PackageName: res.PackageName,
		ExpireAt:    int64(res.ExpireAt),
		Details:     details,
	}, nil
}

// GetAutoReplyList lists zBusiness auto-reply rules.
func (c *Client) GetAutoReplyList(ctx context.Context) ([]AutoReplyItem, error) {
	data, err := c.DoEncryptedGET(ctx, svcAutoReply, "/api/autoreply/list", nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Items []struct {
			ID        wire.FlexibleString   `json:"id"`
			Content   string                `json:"content"`
			Enable    bool                  `json:"enable"`
			StartTime wire.FlexibleInt64    `json:"startTime"`
			EndTime   wire.FlexibleInt64    `json:"endTime"`
			Scope     int                   `json:"scope"`
			UIDs      []wire.FlexibleString `json:"uids"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]AutoReplyItem, len(res.Items))
	for i, it := range res.Items {
		uids := make([]string, len(it.UIDs))
		for j, u := range it.UIDs {
			uids[j] = string(u)
		}
		out[i] = AutoReplyItem{
			ID:        string(it.ID),
			Content:   it.Content,
			Enable:    it.Enable,
			StartTime: int64(it.StartTime),
			EndTime:   int64(it.EndTime),
			Scope:     it.Scope,
			UIDs:      uids,
		}
	}
	return out, nil
}

// CreateAutoReply creates a zBusiness auto-reply rule.
func (c *Client) CreateAutoReply(ctx context.Context, in AutoReplyInput) (AutoReplyItem, error) {
	if strings.TrimSpace(in.Content) == "" {
		return AutoReplyItem{}, errors.New("content must not be empty")
	}
	data, err := c.DoClassEncryptedPOST(ctx, svcAutoReply, "/api/autoreply/create", antiban.ClassWrite, "", map[string]any{
		paramContent:   in.Content,
		"isEnable":     in.Enable,
		paramStartTime: in.StartTime,
		"endTime":      in.EndTime,
		"scope":        in.Scope,
		paramUIDs:      in.UIDs,
	})
	if err != nil {
		return AutoReplyItem{}, err
	}
	var res struct {
		ID wire.FlexibleString `json:"id"`
	}
	_ = json.Unmarshal(data, &res)
	return AutoReplyItem{
		ID:        string(res.ID),
		Content:   in.Content,
		Enable:    in.Enable,
		StartTime: in.StartTime,
		EndTime:   in.EndTime,
		Scope:     in.Scope,
		UIDs:      in.UIDs,
	}, nil
}

// UpdateAutoReply updates an existing zBusiness auto-reply rule.
func (c *Client) UpdateAutoReply(ctx context.Context, id string, in AutoReplyInput) error {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(in.Content) == "" {
		return errors.New("id and content must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcAutoReply, "/api/autoreply/update", antiban.ClassWrite, "", map[string]any{
		"id":           id,
		paramContent:   in.Content,
		"isEnable":     in.Enable,
		paramStartTime: in.StartTime,
		"endTime":      in.EndTime,
		"scope":        in.Scope,
		paramUIDs:      in.UIDs,
	})
	return err
}

// DeleteAutoReply deletes a zBusiness auto-reply rule.
func (c *Client) DeleteAutoReply(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("id must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcAutoReply, "/api/autoreply/delete", antiban.ClassWrite, "", map[string]any{
		"id": id,
	})
	return err
}

// RegisterCatalog registers the zBusiness catalog capability for the account.
func (c *Client) RegisterCatalog(ctx context.Context) error {
	_, err := c.DoClassEncryptedPOST(ctx, svcCatalog, "/api/prodcatalog/catalog/register", antiban.ClassWrite, "", map[string]any{})
	return err
}

// GetCatalogList fetches zBusiness product catalogs.
func (c *Client) GetCatalogList(ctx context.Context, page, count int) ([]CatalogItem, error) {
	if page <= 0 {
		page = 1
	}
	if count <= 0 {
		count = 20
	}
	data, err := c.DoEncryptedPOST(ctx, svcCatalog, "/api/prodcatalog/catalog/list", map[string]any{
		"version_list_catalog": 0,
		paramLimit:             count,
		"last_product_id":      -1,
		paramPage:              page - 1,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Items []struct {
			ID         wire.FlexibleString `json:"id"`
			Name       string              `json:"name"`
			Desc       string              `json:"description"`
			TotalItems int                 `json:"total"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]CatalogItem, len(res.Items))
	for i, it := range res.Items {
		out[i] = CatalogItem{
			ID:          string(it.ID),
			Name:        it.Name,
			Description: it.Desc,
			TotalItems:  it.TotalItems,
		}
	}
	return out, nil
}

// CreateCatalog creates a new zBusiness product catalog.
func (c *Client) CreateCatalog(ctx context.Context, in CatalogInput) (CatalogItem, error) {
	if strings.TrimSpace(in.Name) == "" {
		return CatalogItem{}, errors.New("catalog name must not be empty")
	}
	data, err := c.DoClassEncryptedPOST(ctx, svcCatalog, "/api/prodcatalog/catalog/create", antiban.ClassWrite, "", map[string]any{
		"catalog_name":   in.Name,
		paramDescription: in.Description,
	})
	if err != nil {
		return CatalogItem{}, err
	}
	var res struct {
		ID wire.FlexibleString `json:"id"`
	}
	_ = json.Unmarshal(data, &res)
	return CatalogItem{
		ID:          string(res.ID),
		Name:        in.Name,
		Description: in.Description,
	}, nil
}

// UpdateCatalog updates a zBusiness product catalog.
func (c *Client) UpdateCatalog(ctx context.Context, catalogID string, in CatalogInput) error {
	if strings.TrimSpace(catalogID) == "" || strings.TrimSpace(in.Name) == "" {
		return errors.New("catalog_id and name must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcCatalog, "/api/prodcatalog/catalog/update", antiban.ClassWrite, "", map[string]any{
		paramCatalogID:   catalogID,
		"catalog_name":   in.Name,
		paramDescription: in.Description,
	})
	return err
}

// DeleteCatalog deletes a zBusiness product catalog.
func (c *Client) DeleteCatalog(ctx context.Context, catalogID string) error {
	if strings.TrimSpace(catalogID) == "" {
		return errors.New("catalog_id must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcCatalog, "/api/prodcatalog/catalog/delete", antiban.ClassWrite, "", map[string]any{
		paramCatalogID: catalogID,
	})
	return err
}

// GetProductCatalogList lists products inside catalogID.
func (c *Client) GetProductCatalogList(ctx context.Context, catalogID string, page, count int) ([]ProductCatalogItem, error) {
	if strings.TrimSpace(catalogID) == "" {
		return nil, errors.New("catalog_id must not be empty")
	}
	if page <= 0 {
		page = 1
	}
	if count <= 0 {
		count = 20
	}
	data, err := c.DoEncryptedPOST(ctx, svcCatalog, "/api/prodcatalog/product/list", map[string]any{
		paramCatalogID:    catalogID,
		paramLimit:        count,
		"version_catalog": 0,
		"last_product_id": -1,
		paramPage:         page - 1,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Items []struct {
			ID     wire.FlexibleString `json:"product_id"`
			IDAlt  wire.FlexibleString `json:"id"`
			Name   string              `json:"product_name"`
			Price  wire.FlexibleString `json:"price"`
			Desc   string              `json:"description"`
			Photos []string            `json:"product_photos"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]ProductCatalogItem, len(res.Items))
	for i, it := range res.Items {
		out[i] = ProductCatalogItem{
			ID:          firstNonEmptyStr(string(it.ID), string(it.IDAlt)),
			CatalogID:   catalogID,
			Name:        it.Name,
			Price:       string(it.Price),
			Description: it.Desc,
			Photos:      it.Photos,
		}
	}
	return out, nil
}

// CreateProductCatalog creates a product inside a zBusiness catalog.
func (c *Client) CreateProductCatalog(ctx context.Context, in ProductInput) (ProductCatalogItem, error) {
	if strings.TrimSpace(in.CatalogID) == "" || strings.TrimSpace(in.Name) == "" {
		return ProductCatalogItem{}, errors.New("catalog_id and product name must not be empty")
	}
	data, err := c.DoClassEncryptedPOST(ctx, svcCatalog, "/api/prodcatalog/product/create", antiban.ClassWrite, "", map[string]any{
		paramCatalogID:   in.CatalogID,
		"product_name":   in.Name,
		"price":          in.Price,
		paramDescription: in.Description,
		"product_photos": in.Photos,
	})
	if err != nil {
		return ProductCatalogItem{}, err
	}
	var res struct {
		ID wire.FlexibleString `json:"product_id"`
	}
	_ = json.Unmarshal(data, &res)
	return ProductCatalogItem{
		ID:          string(res.ID),
		CatalogID:   in.CatalogID,
		Name:        in.Name,
		Price:       in.Price,
		Description: in.Description,
		Photos:      in.Photos,
	}, nil
}

// UpdateProductCatalog updates an existing catalog product.
func (c *Client) UpdateProductCatalog(ctx context.Context, productID string, in ProductInput) error {
	if strings.TrimSpace(productID) == "" || strings.TrimSpace(in.CatalogID) == "" {
		return errors.New("product_id and catalog_id must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcCatalog, "/api/prodcatalog/product/update", antiban.ClassWrite, "", map[string]any{
		"product_id":     productID,
		paramCatalogID:   in.CatalogID,
		"product_name":   in.Name,
		"price":          in.Price,
		paramDescription: in.Description,
		"product_photos": in.Photos,
	})
	return err
}

// DeleteProductCatalog deletes a product from a zBusiness catalog.
func (c *Client) DeleteProductCatalog(ctx context.Context, productID, catalogID string) error {
	if strings.TrimSpace(productID) == "" || strings.TrimSpace(catalogID) == "" {
		return errors.New("product_id and catalog_id must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcCatalog, "/api/prodcatalog/product/mdelete", antiban.ClassWrite, "", map[string]any{
		"product_ids":  []string{productID},
		paramCatalogID: catalogID,
	})
	return err
}

// UploadProductPhoto validates (<=10 MiB, JPEG/PNG/WebP, 16..8192px) and uploads a product photo.
func (c *Client) UploadProductPhoto(ctx context.Context, imageBytes []byte, fileName string) (string, error) {
	_, _, mimeType, err := ValidateImageUpload(imageBytes, DefaultMaxImageUploadBytes, DefaultMinImageDim, DefaultMaxImageDim)
	if err != nil {
		return "", err
	}
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	if cleanName == "" || cleanName == "." {
		cleanName = "product" + extJPG
		switch mimeType {
		case mimeImagePNG:
			cleanName = "product" + extPNG
		case mimeImageWebP:
			cleanName = "product" + extWebP
		}
	}
	data, upErr := c.DoMultipartUpload(ctx, svcCatalog, "/api/catalog/product/upload", "file", cleanName, imageBytes, map[string]string{})
	if upErr != nil {
		return "", upErr
	}
	var res struct {
		URL       string `json:"url"`
		NormalURL string `json:"normalUrl"`
		HdURL     string `json:"hdUrl"`
	}
	_ = json.Unmarshal(data, &res)
	return firstNonEmptyStr(res.HdURL, res.URL, res.NormalURL), nil
}
