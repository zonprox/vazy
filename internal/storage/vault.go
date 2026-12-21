package storage

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	// PurposeZaloSession binds encrypted Personal Zalo session cookies and zpw_enk secrets.
	PurposeZaloSession = "zalo_session"
	// PurposeZaloProxy binds encrypted per-account HTTP/SOCKS5 proxy URLs.
	PurposeZaloProxy = "zalo_proxy"
	// PurposeZaloBot binds encrypted Official Zalo Bot tokens.
	PurposeZaloBot = "zalobot_token"
	// PurposeZaloBotWebhook binds encrypted Official Zalo Bot webhook verification keys.
	PurposeZaloBotWebhook = "zalobot_webhook_secret"
	// PurposeAIAPIKey binds encrypted AI provider API keys.
	PurposeAIAPIKey = "ai_api_key"
)

var (
	// ErrSecretNotFound is returned when a vault entry does not exist.
	ErrSecretNotFound = errors.New("vault secret not found")
	// ErrVaultAuthFailed is returned when GCM authentication or AAD context binding fails.
	ErrVaultAuthFailed = errors.New("vault secret authentication failed")
)

// Vault encrypts and stores sensitive credentials in SQLite vault_secrets using AES-256-GCM
// with HKDF-SHA256 derived keys and explicit AAD context binding (purpose|key_version|entity_id).
type Vault struct {
	db   *DB
	aead cipher.AEAD
}

// NewVault creates a Vault backed by db using key material derived from masterKey.
func NewVault(db *DB, masterKey []byte) (*Vault, error) {
	if db == nil {
		return nil, errors.New("db must not be nil")
	}
	if len(masterKey) < 32 {
		return nil, errors.New("masterKey must be at least 32 bytes")
	}
	derivedKey, err := hkdf.Key(sha256.New, masterKey, nil, "vazy-vault-v1", 32)
	if err != nil {
		return nil, fmt.Errorf("derive vault key: %w", err)
	}
	block, err := aes.NewCipher(derivedKey)
	if err != nil {
		return nil, fmt.Errorf("create vault cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create vault GCM: %w", err)
	}
	return &Vault{db: db, aead: aead}, nil
}

// Seal encrypts plaintext with a fresh 12-byte CSPRNG nonce and AAD bound to (purpose, keyVersion, entityID).
func (v *Vault) Seal(ctx context.Context, purpose, entityID string, keyVersion int, plaintext []byte) error {
	purpose = strings.TrimSpace(purpose)
	entityID = strings.TrimSpace(entityID)
	if purpose == "" || entityID == "" {
		return errors.New("purpose and entityID must not be empty")
	}
	if keyVersion < 1 {
		return errors.New("keyVersion must be >= 1")
	}

	nonce := make([]byte, v.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return fmt.Errorf("generate vault nonce: %w", err)
	}

	aad := buildVaultAAD(purpose, keyVersion, entityID)
	ciphertext := v.aead.Seal(nil, nonce, plaintext, aad)
	keyID := makeVaultKeyID(purpose, entityID)
	now := time.Now().Unix()

	if _, err := v.db.SQL().ExecContext(ctx, `
		INSERT INTO vault_secrets (key_id, purpose, entity_id, key_version, nonce_12b, ciphertext, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(key_id) DO UPDATE SET
			purpose = excluded.purpose,
			entity_id = excluded.entity_id,
			key_version = excluded.key_version,
			nonce_12b = excluded.nonce_12b,
			ciphertext = excluded.ciphertext,
			updated_at = excluded.updated_at
	`, keyID, purpose, entityID, keyVersion, nonce, ciphertext, now); err != nil {
		return fmt.Errorf("store vault secret: %w", err)
	}
	v.db.MarkDirty()
	return nil
}

// Open decrypts and authenticates the secret for (purpose, entityID), failing if AAD or GCM tag mismatches.
func (v *Vault) Open(ctx context.Context, purpose, entityID string) ([]byte, error) {
	purpose = strings.TrimSpace(purpose)
	entityID = strings.TrimSpace(entityID)
	if purpose == "" || entityID == "" {
		return nil, errors.New("purpose and entityID must not be empty")
	}

	keyID := makeVaultKeyID(purpose, entityID)
	var (
		storedPurpose  string
		storedEntityID string
		keyVersion     int
		nonce          []byte
		ciphertext     []byte
	)
	err := v.db.SQL().QueryRowContext(ctx, `
		SELECT purpose, entity_id, key_version, nonce_12b, ciphertext
		FROM vault_secrets
		WHERE key_id = ?
	`, keyID).Scan(&storedPurpose, &storedEntityID, &keyVersion, &nonce, &ciphertext)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSecretNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query vault secret: %w", err)
	}

	if storedPurpose != purpose || storedEntityID != entityID || len(nonce) != v.aead.NonceSize() {
		return nil, ErrVaultAuthFailed
	}

	aad := buildVaultAAD(purpose, keyVersion, entityID)
	plaintext, err := v.aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrVaultAuthFailed, err)
	}
	return plaintext, nil
}

// Delete removes a secret from vault_secrets.
func (v *Vault) Delete(ctx context.Context, purpose, entityID string) error {
	keyID := makeVaultKeyID(strings.TrimSpace(purpose), strings.TrimSpace(entityID))
	res, err := v.db.SQL().ExecContext(ctx, `DELETE FROM vault_secrets WHERE key_id = ?`, keyID)
	if err != nil {
		return fmt.Errorf("delete vault secret: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n > 0 {
		v.db.MarkDirty()
	}
	return nil
}

// Exists reports whether a secret exists for (purpose, entityID).
func (v *Vault) Exists(ctx context.Context, purpose, entityID string) (bool, error) {
	keyID := makeVaultKeyID(strings.TrimSpace(purpose), strings.TrimSpace(entityID))
	var exists int
	err := v.db.SQL().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM vault_secrets WHERE key_id = ?)`, keyID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check vault secret existence: %w", err)
	}
	return exists == 1, nil
}

func makeVaultKeyID(purpose, entityID string) string {
	return purpose + ":" + entityID
}

func buildVaultAAD(purpose string, keyVersion int, entityID string) []byte {
	return fmt.Appendf(nil, "%s|%d|%s", purpose, keyVersion, entityID)
}
