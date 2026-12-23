package api

import (
	"context"
	"encoding/json/v2"
	"errors"
	"strings"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

// BankInfo describes a supported Vietnamese bank directory entry.
type BankInfo struct {
	BIN       string `json:"bin"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	ShortName string `json:"short_name"`
	LogoURL   string `json:"logo_url,omitempty"`
}

// BankAccount describes a saved bank account for quick transfers / VietQR cards.
type BankAccount struct {
	ID         string `json:"id"`
	BIN        string `json:"bin"`
	BankName   string `json:"bank_name"`
	BankNumber string `json:"bank_number"`
	HolderName string `json:"holder_name"`
	IsDefault  bool   `json:"is_default"`
}

// BankAccountInput specifies parameters to create or update a saved bank account.
type BankAccountInput struct {
	BIN        string
	BankName   string
	BankNumber string
	HolderName string
	IsDefault  bool
}

// VietnamBankBINs maps 60+ Vietnamese NAPAS bank BIN codes to canonical short codes & names.
var VietnamBankBINs = map[string]BankInfo{
	"970436": {BIN: "970436", Code: "VCB", Name: "Vietcombank", ShortName: "Vietcombank"},
	"970407": {BIN: "970407", Code: "TCB", Name: "Techcombank", ShortName: "Techcombank"},
	"970422": {BIN: "970422", Code: "MB", Name: "MB Bank", ShortName: "MBBank"},
	"970416": {BIN: "970416", Code: "ACB", Name: "Asia Commercial Bank", ShortName: "ACB"},
	"970418": {BIN: "970418", Code: "BIDV", Name: "BIDV Bank", ShortName: "BIDV"},
	"970415": {BIN: "970415", Code: "CTG", Name: "VietinBank", ShortName: "VietinBank"},
	"970432": {BIN: "970432", Code: "VPB", Name: "VPBank", ShortName: "VPBank"},
	"970423": {BIN: "970423", Code: "TPB", Name: "TPBank", ShortName: "TPBank"},
	"970403": {BIN: "970403", Code: "STB", Name: "Sacombank", ShortName: "Sacombank"},
	"970437": {BIN: "970437", Code: "HDB", Name: "HDBank", ShortName: "HDBank"},
	"970441": {BIN: "970441", Code: "VIB", Name: "VIB Bank", ShortName: "VIB"},
	"970443": {BIN: "970443", Code: "SHB", Name: "SHB Bank", ShortName: "SHB"},
	"970448": {BIN: "970448", Code: "OCB", Name: "OCB Bank", ShortName: "OCB"},
	"970426": {BIN: "970426", Code: "MSB", Name: "MSB Bank", ShortName: "MSB"},
	"970431": {BIN: "970431", Code: "EIB", Name: "Eximbank", ShortName: "Eximbank"},
	"970449": {BIN: "970449", Code: "LPB", Name: "LPBank", ShortName: "LPBank"},
	"970440": {BIN: "970440", Code: "SSB", Name: "SeABank", ShortName: "SeABank"},
	"970405": {BIN: "970405", Code: "VBA", Name: "Agribank", ShortName: "Agribank"},
	"970409": {BIN: "970409", Code: "BAB", Name: "Bac A Bank", ShortName: "BacABank"},
	"970428": {BIN: "970428", Code: "NAB", Name: "Nam A Bank", ShortName: "NamABank"},
	"970425": {BIN: "970425", Code: "ABB", Name: "ABBank", ShortName: "ABBANK"},
	"970427": {BIN: "970427", Code: "VAB", Name: "VietABank", ShortName: "VietABank"},
	"970454": {BIN: "970454", Code: "BVB", Name: "BVBank", ShortName: "BVBank"},
	"970419": {BIN: "970419", Code: "NCB", Name: "NCB Bank", ShortName: "NCB"},
	"970452": {BIN: "970452", Code: "KLB", Name: "KienlongBank", ShortName: "KienlongBank"},
	"970430": {BIN: "970430", Code: "PGB", Name: "PGBank", ShortName: "PGBank"},
	"970400": {BIN: "970400", Code: "SGB", Name: "SaigonBank", ShortName: "SAIGONBANK"},
	"970444": {BIN: "970444", Code: "CBB", Name: "CBBank", ShortName: "CBBank"},
	"970414": {BIN: "970414", Code: "OJB", Name: "OceanBank", ShortName: "Oceanbank"},
	"970408": {BIN: "970408", Code: "GPB", Name: "GPBank", ShortName: "GPBank"},
	"970433": {BIN: "970433", Code: "VBB", Name: "VietBank", ShortName: "VietBank"},
	"970429": {BIN: "970429", Code: "SCB", Name: "SCB Bank", ShortName: "SCB"},
	"970412": {BIN: "970412", Code: "PVCB", Name: "PVcomBank", ShortName: "PVcomBank"},
	"970438": {BIN: "970438", Code: "BVB2", Name: "BaoViet Bank", ShortName: "BaoVietBank"},
	"970446": {BIN: "970446", Code: "COOP", Name: "Co-opBank", ShortName: "COOPBANK"},
	"970406": {BIN: "970406", Code: "DOB", Name: "DongA Bank", ShortName: "DongABank"},
	"970424": {BIN: "970424", Code: "SHBVN", Name: "Shinhan Bank", ShortName: "ShinhanBank"},
	"970457": {BIN: "970457", Code: "WVN", Name: "Woori Bank", ShortName: "Woori"},
	"970458": {BIN: "970458", Code: "UOB", Name: "UOB Vietnam", ShortName: "UOB"},
	"970410": {BIN: "970410", Code: "SCVN", Name: "Standard Chartered", ShortName: "StandardChartered"},
	"458761": {BIN: "458761", Code: "HSBC", Name: "HSBC Vietnam", ShortName: "HSBC"},
	"422589": {BIN: "422589", Code: "CIMB", Name: "CIMB Vietnam", ShortName: "CIMB"},
	"970439": {BIN: "970439", Code: "PBVN", Name: "Public Bank", ShortName: "PublicBank"},
	"970434": {BIN: "970434", Code: "IVB", Name: "Indovina Bank", ShortName: "IndovinaBank"},
	"970421": {BIN: "970421", Code: "VRB", Name: "Vietnam-Russia Bank", ShortName: "VRB"},
	"970455": {BIN: "970455", Code: "IBKHN", Name: "IBK Hanoi", ShortName: "IBKHN"},
	"970456": {BIN: "970456", Code: "IBKHCM", Name: "IBK HCM", ShortName: "IBKHCM"},
	"970462": {BIN: "970462", Code: "KBHN", Name: "Kookmin Hanoi", ShortName: "KookminHN"},
	"970463": {BIN: "970463", Code: "KBHCM", Name: "Kookmin HCM", ShortName: "KookminHCM"},
	"970466": {BIN: "970466", Code: "KEBHANAHCM", Name: "KEB Hana HCM", ShortName: "KEBHanaHCM"},
	"970467": {BIN: "970467", Code: "KEBHANAHN", Name: "KEB Hana Hanoi", ShortName: "KEBHanaHN"},
	"970465": {BIN: "970465", Code: "SINOPAC", Name: "Bank SinoPac", ShortName: "SinoPac"},
	"533948": {BIN: "533948", Code: "CITI", Name: "Citibank Vietnam", ShortName: "Citibank"},
	"796500": {BIN: "796500", Code: "DBS", Name: "DBS Bank", ShortName: "DBSBank"},
	"801011": {BIN: "801011", Code: "NHB", Name: "Nonghyup Bank", ShortName: "Nonghyup"},
	"970459": {BIN: "970459", Code: "HLBVN", Name: "Hong Leong Bank", ShortName: "HongLeong"},
	"963388": {BIN: "963388", Code: "TIMO", Name: "Timo Digital Bank", ShortName: "Timo"},
	"546034": {BIN: "546034", Code: "CAKE", Name: "CAKE by VPBank", ShortName: "CAKE"},
	"546035": {BIN: "546035", Code: "UBANK", Name: "Ubank by VPBank", ShortName: "Ubank"},
	"971005": {BIN: "971005", Code: "VTLMONEY", Name: "Viettel Money", ShortName: "ViettelMoney"},
	"971011": {BIN: "971011", Code: "VNPTMONEY", Name: "VNPT Money", ShortName: "VNPTMoney"},
	"970460": {BIN: "970460", Code: "VFC", Name: "VietCredit", ShortName: "VietCredit"},
	"970464": {BIN: "970464", Code: "TNEX", Name: "TNEX Digital Bank", ShortName: "TNEX"},
	"970468": {BIN: "970468", Code: "LIOBANK", Name: "Liobank", ShortName: "Liobank"},
}

// ResolveBankBIN validates a 6-digit BIN or resolves a bank short code/name into its 6-digit BIN.
func ResolveBankBIN(binOrCode string) string {
	trimmed := strings.TrimSpace(binOrCode)
	if trimmed == "" {
		return ""
	}
	if _, ok := VietnamBankBINs[trimmed]; ok {
		return trimmed
	}
	upper := strings.ToUpper(trimmed)
	for bin, info := range VietnamBankBINs {
		if strings.EqualFold(info.Code, upper) || strings.EqualFold(info.ShortName, trimmed) {
			return bin
		}
	}
	return ""
}

// GetListBank fetches Zalo's supported bank directory.
func (c *Client) GetListBank(ctx context.Context) ([]BankInfo, error) {
	data, err := c.DoEncryptedGET(ctx, svcZimsg, "/api/transfer/conf", nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Banks []struct {
			BIN       wire.FlexibleString `json:"bin"`
			Code      string              `json:"code"`
			Name      string              `json:"name"`
			ShortName string              `json:"shortName"`
			LogoURL   string              `json:"logo"`
		} `json:"banks"`
		List []struct {
			BIN       wire.FlexibleString `json:"bin"`
			Code      string              `json:"code"`
			Name      string              `json:"name"`
			ShortName string              `json:"shortName"`
			LogoURL   string              `json:"logo"`
		} `json:"list"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	src := res.Banks
	if len(src) == 0 {
		src = res.List
	}
	out := make([]BankInfo, len(src))
	for i, b := range src {
		out[i] = BankInfo{
			BIN:       string(b.BIN),
			Code:      b.Code,
			Name:      b.Name,
			ShortName: b.ShortName,
			LogoURL:   b.LogoURL,
		}
	}
	return out, nil
}

// GetListBankAccount fetches the user's saved bank accounts on Zalo.
func (c *Client) GetListBankAccount(ctx context.Context) ([]BankAccount, error) {
	data, err := c.DoEncryptedGET(ctx, svcZimsg, "/api/transfer/list", map[string]any{
		paramPage:  1,
		paramLimit: 50,
	})
	if err != nil {
		return nil, err
	}
	type bankAcctWire struct {
		ID         wire.FlexibleString `json:"id"`
		AccountID  wire.FlexibleString `json:"account_id"`
		BIN        wire.FlexibleString `json:"bin"`
		BankName   string              `json:"bankName"`
		BankNameSn string              `json:"bank_name"`
		BankNum    string              `json:"bankNumber"`
		BankNumSn  string              `json:"bank_number"`
		Holder     string              `json:"holderName"`
		HolderSn   string              `json:"holder_name"`
		IsDefault  int                 `json:"isDefault"`
		IsDefSn    int                 `json:"is_default"`
	}
	var res struct {
		MyBanks  []bankAcctWire `json:"myBanks"`
		Accounts []bankAcctWire `json:"accounts"`
		List     []bankAcctWire `json:"list"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	src := res.MyBanks
	if len(src) == 0 {
		src = res.Accounts
	}
	if len(src) == 0 {
		src = res.List
	}
	out := make([]BankAccount, len(src))
	for i, a := range src {
		out[i] = BankAccount{
			ID:         firstNonEmptyStr(string(a.ID), string(a.AccountID)),
			BIN:        string(a.BIN),
			BankName:   firstNonEmptyStr(a.BankName, a.BankNameSn),
			BankNumber: firstNonEmptyStr(a.BankNum, a.BankNumSn),
			HolderName: firstNonEmptyStr(a.Holder, a.HolderSn),
			IsDefault:  a.IsDefault == 1 || a.IsDefSn == 1,
		}
	}
	return out, nil
}

// CreateBankAccount creates a saved bank account on Zalo.
func (c *Client) CreateBankAccount(ctx context.Context, in BankAccountInput) (BankAccount, error) {
	bin := ResolveBankBIN(in.BIN)
	if bin == "" || strings.TrimSpace(in.BankNumber) == "" {
		return BankAccount{}, errors.New("valid bank BIN and bank_number are required")
	}
	isDef := 0
	if in.IsDefault {
		isDef = 1
	}
	data, err := c.DoClassEncryptedPOST(ctx, svcZimsg, "/api/transfer/create", antiban.ClassWrite, "", map[string]any{
		"bin":         bin,
		"bank_number": strings.TrimSpace(in.BankNumber),
		"holder_name": strings.TrimSpace(in.HolderName),
		paramLanguage: c.sessionLang(),
		"isDefault":   isDef,
	})
	if err != nil {
		return BankAccount{}, err
	}
	var res struct {
		ID wire.FlexibleString `json:"id"`
	}
	_ = json.Unmarshal(data, &res)
	return BankAccount{
		ID:         string(res.ID),
		BIN:        bin,
		BankName:   in.BankName,
		BankNumber: strings.TrimSpace(in.BankNumber),
		HolderName: strings.TrimSpace(in.HolderName),
		IsDefault:  in.IsDefault,
	}, nil
}

// UpdateBankAccount updates a saved bank account on Zalo.
func (c *Client) UpdateBankAccount(ctx context.Context, bankAccountID string, in BankAccountInput) error {
	bin := ResolveBankBIN(in.BIN)
	if strings.TrimSpace(bankAccountID) == "" || bin == "" || strings.TrimSpace(in.BankNumber) == "" {
		return errors.New("bank_account_id, valid BIN, and bank_number are required")
	}
	isDef := 0
	if in.IsDefault {
		isDef = 1
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcZimsg, "/api/transfer/update", antiban.ClassWrite, "", map[string]any{
		"account_id":  bankAccountID,
		"bin":         bin,
		"bank_number": strings.TrimSpace(in.BankNumber),
		"holder_name": strings.TrimSpace(in.HolderName),
		paramLanguage: c.sessionLang(),
		"isDefault":   isDef,
	})
	return err
}

// DeleteBankAccount deletes a saved bank account by ID.
func (c *Client) DeleteBankAccount(ctx context.Context, bankAccountID string) error {
	if strings.TrimSpace(bankAccountID) == "" {
		return errors.New("bank_account_id must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcZimsg, "/api/transfer/delete", antiban.ClassWrite, "", map[string]any{
		"account_id":  bankAccountID,
		"is_default":  0,
		paramLanguage: c.sessionLang(),
	})
	return err
}
