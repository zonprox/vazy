package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"golang.org/x/crypto/argon2"

	"vazy/internal/storage"
)

const (
	// TurnstileActionSetup is the required Turnstile action for first-run admin setup.
	TurnstileActionSetup = "admin_setup"
	// TurnstileActionLogin is the required Turnstile action for operator login.
	TurnstileActionLogin = "admin_login"

	minPasswordLen   = 12
	maxPasswordLen   = 256
	sessionTTL       = 7 * 24 * time.Hour
	setupCodeLength  = 24
	rateLimitWindow  = 15 * time.Minute
	maxSetupAttempts = 5
	maxLoginAttempts = 10

	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 2
	argonKeyLen  = 32
	argonSaltLen = 16
)

var (
	usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,32}$`)
	setupAlphabet   = []byte("ABCDEFGHJKLMNPQRSTUVWXYZ23456789") // 32-char unambiguous Crockford-like alphabet

	// ErrAlreadyInitialized indicates the singleton admin account already exists.
	ErrAlreadyInitialized = errors.New("admin account already initialized")
	// ErrInvalidCredentials indicates incorrect username or password.
	ErrInvalidCredentials = errors.New("invalid username or password")
	// ErrInvalidSetupCode indicates missing or incorrect bootstrap setup code.
	ErrInvalidSetupCode = errors.New("invalid bootstrap setup code")
	// ErrInvalidInput indicates validation failure (username, password policy, or locale).
	ErrInvalidInput = errors.New("invalid input")
	// ErrRateLimited indicates too many failed attempts within the rate-limit window.
	ErrRateLimited = errors.New("rate limit exceeded")
	// ErrUnauthorized indicates missing, expired, or invalid operator session.
	ErrUnauthorized = errors.New("unauthorized session")
)

// AdminProfile represents the public profile of the sole operator admin account.
type AdminProfile struct {
	Username        string `json:"username"`
	DisplayName     string `json:"display_name"`
	PreferredLocale string `json:"preferred_locale"`
}

// AuthStatus represents the response payload for GET /api/v1/auth/status.
type AuthStatus struct {
	Initialized       bool          `json:"initialized"`
	Authenticated     bool          `json:"authenticated"`
	RequiresSetupCode bool          `json:"requires_setup_code"`
	TurnstileSiteKey  string        `json:"turnstile_site_key"`
	Admin             *AdminProfile `json:"admin,omitempty"`
}

// SetupRequest holds validated inputs for first-run admin account creation.
type SetupRequest struct {
	Username        string
	Password        string
	DisplayName     string
	PreferredLocale string
	SetupCode       string
	TurnstileToken  string
	ClientIP        string
	UserAgent       string
}

// LoginRequest holds inputs for operator login.
type LoginRequest struct {
	Username       string
	Password       string
	TurnstileToken string
	PriorToken     string
	ClientIP       string
	UserAgent      string
}

// SessionResult holds the authenticated admin profile and newly issued opaque session token.
type SessionResult struct {
	Admin     AdminProfile
	Token     string
	ExpiresAt time.Time
}

const (
	sessionCacheTTL     = 30 * time.Second
	maxSessionCacheSize = 128
	maxArgonConcurrent  = 2
)

type cachedSessionEntry struct {
	verified    VerifiedSession
	uaHash      string
	cachedUntil time.Time
}

// Service manages admin account bootstrap, Argon2id credentials, operator sessions,
// setup-code / login rate limiting, and Turnstile verification.
type Service struct {
	db               *storage.DB
	turnstile        *TurnstileVerifier
	turnstileSiteKey string
	requireSetupCode bool
	setupOut         io.Writer
	now              func() time.Time

	initialized atomic.Bool

	setupMu   sync.Mutex
	setupCode []byte

	setupLimiter *attemptLimiter
	loginLimiter *attemptLimiter
	argonSem     chan struct{}

	sessCacheMu sync.RWMutex
	sessCache   map[string]cachedSessionEntry
}

// Options configures the auth Service.
type Options struct {
	RequireSetupCode bool
	Turnstile        *TurnstileVerifier
	TurnstileSiteKey string
	SetupOutput      io.Writer
	Now              func() time.Time
}

// NewService creates an auth Service, checks initialization state, and emits a one-time
// CSPRNG Setup Code to SetupOutput (default os.Stdout) when RequireSetupCode is true and uninitialized.
func NewService(ctx context.Context, db *storage.DB, opts Options) (*Service, error) {
	if db == nil {
		return nil, errors.New("db must not be nil")
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	setupOut := opts.SetupOutput
	if setupOut == nil {
		setupOut = os.Stdout
	}

	var exists int
	if err := db.SQL().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_accounts WHERE id = 1)`).Scan(&exists); err != nil {
		return nil, fmt.Errorf("check admin initialization: %w", err)
	}

	svc := &Service{
		db:               db,
		turnstile:        opts.Turnstile,
		turnstileSiteKey: opts.TurnstileSiteKey,
		requireSetupCode: opts.RequireSetupCode,
		setupOut:         setupOut,
		now:              nowFn,
		setupLimiter:     newAttemptLimiter(maxSetupAttempts, rateLimitWindow, nowFn),
		loginLimiter:     newAttemptLimiter(maxLoginAttempts, rateLimitWindow, nowFn),
		argonSem:         make(chan struct{}, maxArgonConcurrent),
		sessCache:        make(map[string]cachedSessionEntry),
	}
	svc.initialized.Store(exists == 1)

	if exists == 0 && opts.RequireSetupCode {
		code, err := generateSetupCode(setupCodeLength)
		if err != nil {
			return nil, fmt.Errorf("generate bootstrap setup code: %w", err)
		}
		svc.setupCode = code
		_, _ = fmt.Fprintf(setupOut, "[VAZY_BOOTSTRAP] One-time Setup Code: %s\n", string(code))
	}

	return svc, nil
}

// IsInitialized reports whether the sole admin account (id = 1) exists.
func (s *Service) IsInitialized(ctx context.Context) (bool, error) {
	if s.initialized.Load() {
		return true, nil
	}
	var exists int
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_accounts WHERE id = 1)`).Scan(&exists); err != nil {
		return false, err
	}
	if exists == 1 {
		s.initialized.Store(true)
		return true, nil
	}
	return false, nil
}

// Status returns the current initialization, authentication, and Turnstile status.
func (s *Service) Status(ctx context.Context, rawToken, userAgent string) (AuthStatus, error) {
	initDone, err := s.IsInitialized(ctx)
	if err != nil {
		return AuthStatus{}, err
	}

	status := AuthStatus{
		Initialized:       initDone,
		Authenticated:     false,
		RequiresSetupCode: !initDone && s.requireSetupCode,
		TurnstileSiteKey:  s.turnstileSiteKey,
	}

	if initDone && strings.TrimSpace(rawToken) != "" {
		admin, err := s.Authenticate(ctx, rawToken, userAgent)
		if err == nil {
			status.Authenticated = true
			status.Admin = &admin
		}
	}
	return status, nil
}

// SetupAdmin atomically creates the sole admin account (id = 1) inside a SQLite BEGIN IMMEDIATE transaction.
// Concurrent or subsequent calls fail with ErrAlreadyInitialized.
func (s *Service) SetupAdmin(ctx context.Context, req SetupRequest) (SessionResult, error) {
	initDone, err := s.IsInitialized(ctx)
	if err != nil {
		return SessionResult{}, err
	}
	if initDone {
		return SessionResult{}, ErrAlreadyInitialized
	}

	username := strings.TrimSpace(req.Username)
	if !usernamePattern.MatchString(username) {
		return SessionResult{}, fmt.Errorf("%w: username must match ^[a-zA-Z0-9._-]{3,32}$", ErrInvalidInput)
	}
	if err := validatePassword(req.Password); err != nil {
		return SessionResult{}, err
	}
	locale := normalizeLocale(req.PreferredLocale)
	if locale == "" {
		return SessionResult{}, fmt.Errorf("%w: preferred_locale must be 'en' or 'vi'", ErrInvalidInput)
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" {
		displayName = username
	}
	if len(displayName) > 64 {
		return SessionResult{}, fmt.Errorf("%w: display_name exceeds 64 characters", ErrInvalidInput)
	}

	if s.turnstile != nil && s.turnstile.Enabled() {
		if err := s.turnstile.Verify(ctx, req.TurnstileToken, TurnstileActionSetup, req.ClientIP); err != nil {
			return SessionResult{}, err
		}
	}

	clientKey := clientLimitKey(req.ClientIP)
	if s.requireSetupCode {
		// Atomically verify rate-limit budget and constant-time setup code under the limiter lock:
		// failed codes immediately consume attempts with zero concurrent TOCTOU bypass, while valid
		// concurrent setup requests proceed cleanly to single-admin BEGIN IMMEDIATE arbitration.
		allowed, matched := s.setupLimiter.verifyUnderLimit(clientKey, func() bool {
			return s.verifySetupCode(req.SetupCode)
		})
		if !allowed {
			return SessionResult{}, ErrRateLimited
		}
		if !matched {
			return SessionResult{}, ErrInvalidSetupCode
		}
	}

	releaseArgon, err := s.acquireArgonSlot(ctx)
	if err != nil {
		return SessionResult{}, err
	}
	if s.initialized.Load() {
		releaseArgon()
		return SessionResult{}, ErrAlreadyInitialized
	}
	passwordHash, err := HashPassword(req.Password)
	releaseArgon()
	if err != nil {
		return SessionResult{}, fmt.Errorf("hash password: %w", err)
	}

	rawToken, tokenHash, err := generateSessionToken()
	if err != nil {
		return SessionResult{}, fmt.Errorf("generate session token: %w", err)
	}

	now := s.now().UTC()
	nowUnix := now.Unix()
	expiresAt := now.Add(sessionTTL)

	tx, err := s.db.BeginImmediate(ctx)
	if err != nil {
		return SessionResult{}, fmt.Errorf("begin setup transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_accounts WHERE id = 1)`).Scan(&exists); err != nil {
		return SessionResult{}, fmt.Errorf("check existing admin in tx: %w", err)
	}
	if exists == 1 {
		s.initialized.Store(true)
		return SessionResult{}, ErrAlreadyInitialized
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO admin_accounts (id, username, display_name, password_hash, preferred_locale, created_at, updated_at)
		VALUES (1, ?, ?, ?, ?, ?, ?)
	`, username, displayName, passwordHash, locale, nowUnix, nowUnix); err != nil {
		return SessionResult{}, fmt.Errorf("insert admin account: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO operator_sessions (session_hash, admin_id, user_agent_hash, expires_at, created_at)
		VALUES (?, 1, ?, ?, ?)
	`, tokenHash, hashUserAgent(req.UserAgent), expiresAt.Unix(), nowUnix); err != nil {
		return SessionResult{}, fmt.Errorf("create initial session: %w", err)
	}

	if err := insertAuditLogTx(ctx, tx, "admin.setup", username, "Initial admin account created", nowUnix); err != nil {
		return SessionResult{}, fmt.Errorf("record audit log: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return SessionResult{}, fmt.Errorf("commit setup transaction: %w", err)
	}

	s.initialized.Store(true)
	s.wipeSetupCode()
	s.setupLimiter.reset(clientKey)
	s.db.MarkDirty()

	return SessionResult{
		Admin: AdminProfile{
			Username:        username,
			DisplayName:     displayName,
			PreferredLocale: locale,
		},
		Token:     rawToken,
		ExpiresAt: expiresAt,
	}, nil
}

// Login authenticates the sole admin account, enforces Turnstile and rate limits, and rotates the session token.
func (s *Service) Login(ctx context.Context, req LoginRequest) (SessionResult, error) {
	initDone, err := s.IsInitialized(ctx)
	if err != nil {
		return SessionResult{}, err
	}
	if !initDone {
		return SessionResult{}, ErrInvalidCredentials
	}

	clientKey := clientLimitKey(req.ClientIP)
	if !s.loginLimiter.allow(clientKey) {
		return SessionResult{}, ErrRateLimited
	}

	if s.turnstile != nil && s.turnstile.Enabled() {
		if err := s.turnstile.Verify(ctx, req.TurnstileToken, TurnstileActionLogin, req.ClientIP); err != nil {
			return SessionResult{}, err
		}
	}

	// Atomically reserve the login attempt AND bound concurrent Argon2id calls (max 2 × 64 MiB = 128 MiB)
	// before password hashing so concurrent bursts cannot OOM-kill a 512 MiB container or bypass maxLoginAttempts.
	if !s.loginLimiter.reserve(clientKey) {
		return SessionResult{}, ErrRateLimited
	}
	releaseArgon, err := s.acquireArgonSlot(ctx)
	if err != nil {
		return SessionResult{}, err
	}
	defer releaseArgon()

	var (
		storedUsername string
		displayName    string
		passwordHash   string
		locale         string
	)
	err = s.db.SQL().QueryRowContext(ctx, `
		SELECT username, display_name, password_hash, preferred_locale
		FROM admin_accounts
		WHERE id = 1
	`).Scan(&storedUsername, &displayName, &passwordHash, &locale)
	if errors.Is(err, sql.ErrNoRows) {
		// Perform equivalent Argon2id work to prevent username-existence timing side-channels.
		_ = argon2.IDKey([]byte(req.Password), make([]byte, argonSaltLen), argonTime, argonMemory, argonThreads, argonKeyLen)
		return SessionResult{}, ErrInvalidCredentials
	}
	if err != nil {
		return SessionResult{}, fmt.Errorf("query admin account: %w", err)
	}

	ok, err := VerifyPassword(req.Password, passwordHash)
	if err != nil {
		return SessionResult{}, fmt.Errorf("verify password: %w", err)
	}
	usernameMatch := subtle.ConstantTimeCompare(
		sha256DigestBytes(strings.TrimSpace(req.Username)),
		sha256DigestBytes(storedUsername),
	) == 1
	if !ok || !usernameMatch {
		return SessionResult{}, ErrInvalidCredentials
	}

	rawToken, tokenHash, err := generateSessionToken()
	if err != nil {
		return SessionResult{}, fmt.Errorf("generate session token: %w", err)
	}

	now := s.now().UTC()
	nowUnix := now.Unix()
	expiresAt := now.Add(sessionTTL)

	tx, err := s.db.BeginImmediate(ctx)
	if err != nil {
		return SessionResult{}, fmt.Errorf("begin login transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM operator_sessions WHERE expires_at <= ?`, nowUnix); err != nil {
		return SessionResult{}, fmt.Errorf("prune expired sessions: %w", err)
	}

	if prior := strings.TrimSpace(req.PriorToken); prior != "" {
		priorHash := hashToken(prior)
		if _, err := tx.ExecContext(ctx, `DELETE FROM operator_sessions WHERE session_hash = ?`, priorHash); err != nil {
			return SessionResult{}, fmt.Errorf("rotate prior session: %w", err)
		}
		s.invalidateSessionCache(priorHash)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO operator_sessions (session_hash, admin_id, user_agent_hash, expires_at, created_at)
		VALUES (?, 1, ?, ?, ?)
	`, tokenHash, hashUserAgent(req.UserAgent), expiresAt.Unix(), nowUnix); err != nil {
		return SessionResult{}, fmt.Errorf("insert session: %w", err)
	}

	if err := insertAuditLogTx(ctx, tx, "admin.login", storedUsername, "Operator signed in", nowUnix); err != nil {
		return SessionResult{}, fmt.Errorf("record audit log: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return SessionResult{}, fmt.Errorf("commit login transaction: %w", err)
	}

	s.loginLimiter.reset(clientKey)
	s.db.MarkDirty()

	return SessionResult{
		Admin: AdminProfile{
			Username:        storedUsername,
			DisplayName:     displayName,
			PreferredLocale: locale,
		},
		Token:     rawToken,
		ExpiresAt: expiresAt,
	}, nil
}

// VerifiedSession holds the authenticated operator profile plus session identity/expiry for WS revocation.
type VerifiedSession struct {
	Admin       AdminProfile
	SessionHash string
	ExpiresAt   time.Time
}

// SessionHash returns the deterministic SHA-256 session identifier for an opaque token (empty if blank).
func SessionHash(rawToken string) string {
	if strings.TrimSpace(rawToken) == "" {
		return ""
	}
	return hashToken(rawToken)
}

// Authenticate validates an opaque operator session token and returns the associated AdminProfile.
func (s *Service) Authenticate(ctx context.Context, rawToken, userAgent string) (AdminProfile, error) {
	sess, err := s.AuthenticateSession(ctx, rawToken, userAgent)
	if err != nil {
		return AdminProfile{}, err
	}
	return sess.Admin, nil
}

// AuthenticateSession validates an opaque operator session token and returns profile, session hash, and expiry.
func (s *Service) AuthenticateSession(ctx context.Context, rawToken, userAgent string) (VerifiedSession, error) {
	if strings.TrimSpace(rawToken) == "" {
		return VerifiedSession{}, ErrUnauthorized
	}
	tokenHash := hashToken(rawToken)
	now := s.now().UTC()
	nowUnix := now.Unix()
	expectedUAHash := hashUserAgent(userAgent)

	// Fast-path RAM cache avoids 2-table SQLite WASM JOIN on every parallel media/API request.
	s.sessCacheMu.RLock()
	cached, hit := s.sessCache[tokenHash]
	s.sessCacheMu.RUnlock()
	if hit && now.Before(cached.cachedUntil) && cached.verified.ExpiresAt.Unix() > nowUnix {
		if subtle.ConstantTimeCompare([]byte(cached.uaHash), []byte(expectedUAHash)) != 1 {
			return VerifiedSession{}, ErrUnauthorized
		}
		return cached.verified, nil
	}

	var (
		profile       AdminProfile
		storedUAHash  string
		expiresAtUnix int64
	)
	err := s.db.SQL().QueryRowContext(ctx, `
		SELECT a.username, a.display_name, a.preferred_locale, s.user_agent_hash, s.expires_at
		FROM operator_sessions s
		JOIN admin_accounts a ON a.id = s.admin_id
		WHERE s.session_hash = ? AND a.id = 1
	`, tokenHash).Scan(&profile.Username, &profile.DisplayName, &profile.PreferredLocale, &storedUAHash, &expiresAtUnix)
	if errors.Is(err, sql.ErrNoRows) {
		s.invalidateSessionCache(tokenHash)
		return VerifiedSession{}, ErrUnauthorized
	}
	if err != nil {
		return VerifiedSession{}, fmt.Errorf("query session: %w", err)
	}
	if expiresAtUnix <= nowUnix {
		s.invalidateSessionCache(tokenHash)
		return VerifiedSession{}, ErrUnauthorized
	}
	if subtle.ConstantTimeCompare([]byte(storedUAHash), []byte(expectedUAHash)) != 1 {
		return VerifiedSession{}, ErrUnauthorized
	}
	verified := VerifiedSession{
		Admin:       profile,
		SessionHash: tokenHash,
		ExpiresAt:   time.Unix(expiresAtUnix, 0).UTC(),
	}
	s.putSessionCache(tokenHash, cachedSessionEntry{
		verified:    verified,
		uaHash:      storedUAHash,
		cachedUntil: now.Add(sessionCacheTTL),
	})
	return verified, nil
}

// Logout revokes the operator session associated with rawToken.
func (s *Service) Logout(ctx context.Context, rawToken string) error {
	if strings.TrimSpace(rawToken) == "" {
		return nil
	}
	tokenHash := hashToken(rawToken)
	nowUnix := s.now().UTC().Unix()

	tx, err := s.db.BeginImmediate(ctx)
	if err != nil {
		return fmt.Errorf("begin logout tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var username string
	err = tx.QueryRowContext(ctx, `
		SELECT a.username
		FROM operator_sessions s
		JOIN admin_accounts a ON a.id = s.admin_id
		WHERE s.session_hash = ?
	`, tokenHash).Scan(&username)
	if errors.Is(err, sql.ErrNoRows) {
		return tx.Commit()
	}
	if err != nil {
		return fmt.Errorf("lookup logout session: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM operator_sessions WHERE session_hash = ?`, tokenHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	if err := insertAuditLogTx(ctx, tx, "admin.logout", username, "Operator signed out", nowUnix); err != nil {
		return fmt.Errorf("record audit log: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit logout tx: %w", err)
	}
	s.invalidateSessionCache(tokenHash)
	s.db.MarkDirty()
	return nil
}

// ChangePassword verifies currentPassword, enforces password policy on newPassword,
// rotates ALL operator sessions for admin_id=1, and issues a fresh session token.
func (s *Service) ChangePassword(ctx context.Context, currentPassword, newPassword, userAgent string) (SessionResult, error) {
	if err := validatePassword(newPassword); err != nil {
		return SessionResult{}, err
	}

	var (
		username     string
		displayName  string
		passwordHash string
		locale       string
	)
	err := s.db.SQL().QueryRowContext(ctx, `
		SELECT username, display_name, password_hash, preferred_locale
		FROM admin_accounts WHERE id = 1
	`).Scan(&username, &displayName, &passwordHash, &locale)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionResult{}, ErrUnauthorized
	}
	if err != nil {
		return SessionResult{}, fmt.Errorf("query admin password: %w", err)
	}

	releaseArgon, err := s.acquireArgonSlot(ctx)
	if err != nil {
		return SessionResult{}, err
	}
	defer releaseArgon()

	ok, err := VerifyPassword(currentPassword, passwordHash)
	if err != nil {
		return SessionResult{}, fmt.Errorf("verify current password: %w", err)
	}
	if !ok {
		return SessionResult{}, ErrInvalidCredentials
	}

	newHash, err := HashPassword(newPassword)
	if err != nil {
		return SessionResult{}, fmt.Errorf("hash new password: %w", err)
	}
	rawToken, tokenHash, err := generateSessionToken()
	if err != nil {
		return SessionResult{}, fmt.Errorf("generate rotated session token: %w", err)
	}

	now := s.now().UTC()
	nowUnix := now.Unix()
	expiresAt := now.Add(sessionTTL)

	tx, err := s.db.BeginImmediate(ctx)
	if err != nil {
		return SessionResult{}, fmt.Errorf("begin password rotation tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		UPDATE admin_accounts SET password_hash = ?, updated_at = ? WHERE id = 1
	`, newHash, nowUnix); err != nil {
		return SessionResult{}, fmt.Errorf("update password hash: %w", err)
	}

	// Revoke all existing sessions before inserting the rotated session.
	if _, err := tx.ExecContext(ctx, `DELETE FROM operator_sessions WHERE admin_id = 1`); err != nil {
		return SessionResult{}, fmt.Errorf("revoke prior sessions: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO operator_sessions (session_hash, admin_id, user_agent_hash, expires_at, created_at)
		VALUES (?, 1, ?, ?, ?)
	`, tokenHash, hashUserAgent(userAgent), expiresAt.Unix(), nowUnix); err != nil {
		return SessionResult{}, fmt.Errorf("insert rotated session: %w", err)
	}

	if err := insertAuditLogTx(ctx, tx, "admin.password_changed", username, "Admin password rotated and prior sessions revoked", nowUnix); err != nil {
		return SessionResult{}, fmt.Errorf("record audit log: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return SessionResult{}, fmt.Errorf("commit password rotation: %w", err)
	}

	s.clearSessionCache()
	s.db.MarkDirty()
	return SessionResult{
		Admin: AdminProfile{
			Username:        username,
			DisplayName:     displayName,
			PreferredLocale: locale,
		},
		Token:     rawToken,
		ExpiresAt: expiresAt,
	}, nil
}

// UpdateLocale updates the admin account's preferred UI locale ('en' or 'vi').
func (s *Service) UpdateLocale(ctx context.Context, locale string) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(locale))
	if norm != "en" && norm != "vi" {
		return "", fmt.Errorf("%w: preferred_locale must be 'en' or 'vi'", ErrInvalidInput)
	}
	nowUnix := s.now().UTC().Unix()
	res, err := s.db.SQL().ExecContext(ctx, `
		UPDATE admin_accounts SET preferred_locale = ?, updated_at = ? WHERE id = 1
	`, norm, nowUnix)
	if err != nil {
		return "", fmt.Errorf("update locale: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return "", ErrUnauthorized
	}
	s.clearSessionCache()
	s.db.MarkDirty()
	return norm, nil
}

// HashPassword generates a PHC-formatted Argon2id password hash with a 16-byte CSPRNG salt.
func HashPassword(password string) (string, error) {
	if err := validatePassword(password); err != nil {
		return "", err
	}
	salt := make([]byte, argonSaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", fmt.Errorf("generate argon2id salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemory,
		argonTime,
		argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// VerifyPassword verifies a plaintext password against a PHC-formatted Argon2id hash in constant time.
func VerifyPassword(password, encodedHash string) (bool, error) {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("invalid argon2id hash format")
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errors.New("unsupported argon2id version")
	}

	var memory uint32
	var iterations uint32
	var parallelism uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &parallelism); err != nil {
		return false, errors.New("invalid argon2id parameters")
	}
	if memory < 1024 || iterations < 1 || parallelism < 1 {
		return false, errors.New("unsafe argon2id parameters")
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("decode argon2id salt: %w", err)
	}
	expectedKey, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expectedKey) != argonKeyLen {
		return false, errors.New("invalid argon2id digest")
	}

	derived := argon2.IDKey([]byte(password), salt, iterations, memory, parallelism, argonKeyLen)
	return subtle.ConstantTimeCompare(derived, expectedKey) == 1, nil
}

func (s *Service) verifySetupCode(provided string) bool {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if len(s.setupCode) == 0 {
		return false
	}
	normalized := strings.ToUpper(strings.TrimSpace(provided))
	return subtle.ConstantTimeCompare(sha256DigestBytes(normalized), sha256DigestBytes(string(s.setupCode))) == 1
}

func (s *Service) wipeSetupCode() {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	clear(s.setupCode)
	s.setupCode = nil
}

func validatePassword(password string) error {
	if len(password) < minPasswordLen {
		return fmt.Errorf("%w: password must be at least %d characters", ErrInvalidInput, minPasswordLen)
	}
	if len(password) > maxPasswordLen {
		return fmt.Errorf("%w: password must not exceed %d characters", ErrInvalidInput, maxPasswordLen)
	}
	return nil
}

func normalizeLocale(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return "en"
	}
	if trimmed == "en" || trimmed == "vi" {
		return trimmed
	}
	return ""
}

func generateSetupCode(length int) ([]byte, error) {
	out := make([]byte, length)
	raw := make([]byte, length)
	if _, err := io.ReadFull(rand.Reader, raw); err != nil {
		return nil, err
	}
	for i := range length {
		// Alphabet length 32 divides 256 evenly (zero modulo bias).
		out[i] = setupAlphabet[raw[i]&31]
	}
	return out, nil
}

func generateSessionToken() (rawToken, tokenHash string, err error) {
	buf := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", "", err
	}
	rawToken = base64.RawURLEncoding.EncodeToString(buf)
	return rawToken, hashToken(rawToken), nil
}

func hashToken(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

func hashUserAgent(ua string) string {
	sum := sha256.Sum256([]byte(ua))
	return hex.EncodeToString(sum[:])
}

func sha256DigestBytes(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

func insertAuditLogTx(ctx context.Context, tx *sql.Tx, eventType, actor, summary string, createdAt int64) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO audit_logs (id, admin_id, event_type, account_id, actor, summary, metadata_json, created_at)
		VALUES (?, 1, ?, NULL, ?, ?, '{}', ?)
	`, uuid.NewV7().String(), eventType, actor, summary, createdAt)
	return err
}

func clientLimitKey(clientIP string) string {
	k := strings.TrimSpace(clientIP)
	if k == "" {
		return "unknown"
	}
	trimmed := strings.TrimPrefix(strings.TrimSuffix(k, "]"), "[")
	if addr, err := netip.ParseAddr(trimmed); err == nil {
		addr = addr.Unmap()
		if addr.Is6() {
			return netip.PrefixFrom(addr, 64).Masked().String()
		}
		return addr.String()
	}
	return k
}

func (s *Service) acquireArgonSlot(ctx context.Context) (func(), error) {
	if s.argonSem == nil {
		return func() {}, nil
	}
	select {
	case s.argonSem <- struct{}{}:
		return func() { <-s.argonSem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Service) putSessionCache(tokenHash string, entry cachedSessionEntry) {
	s.sessCacheMu.Lock()
	defer s.sessCacheMu.Unlock()
	if len(s.sessCache) >= maxSessionCacheSize {
		now := s.now().UTC()
		for k, v := range s.sessCache {
			if !now.Before(v.cachedUntil) || v.verified.ExpiresAt.Before(now) {
				delete(s.sessCache, k)
			}
		}
		if len(s.sessCache) >= maxSessionCacheSize {
			clear(s.sessCache)
		}
	}
	s.sessCache[tokenHash] = entry
}

func (s *Service) invalidateSessionCache(tokenHash string) {
	s.sessCacheMu.Lock()
	delete(s.sessCache, tokenHash)
	s.sessCacheMu.Unlock()
}

func (s *Service) clearSessionCache() {
	s.sessCacheMu.Lock()
	clear(s.sessCache)
	s.sessCacheMu.Unlock()
}

const (
	maxLimiterEntries = 4096
)

type attemptWindow struct {
	failures int
	resetAt  time.Time
}

type attemptLimiter struct {
	mu          sync.Mutex
	maxAttempts int
	window      time.Duration
	now         func() time.Time
	entries     map[string]attemptWindow
}

func newAttemptLimiter(maxAttempts int, window time.Duration, now func() time.Time) *attemptLimiter {
	return &attemptLimiter{
		maxAttempts: maxAttempts,
		window:      window,
		now:         now,
		entries:     make(map[string]attemptWindow),
	}
}

func (l *attemptLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	entry, ok := l.entries[key]
	if !ok {
		return true
	}
	if !now.Before(entry.resetAt) {
		delete(l.entries, key)
		return true
	}
	return entry.failures < l.maxAttempts
}

// verifyUnderLimit atomically checks whether key is under maxAttempts and runs a fast,
// constant-time checkFn under the limiter mutex. A failing check immediately consumes an attempt
// (zero concurrent TOCTOU brute-force window), while a passing check does not charge failure budget.
func (l *attemptLimiter) verifyUnderLimit(key string, checkFn func() bool) (allowed bool, matched bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if entry, ok := l.entries[key]; ok {
		if !now.Before(entry.resetAt) {
			delete(l.entries, key)
		} else if entry.failures >= l.maxAttempts {
			return false, false
		}
	}
	if checkFn() {
		return true, true
	}
	l.evictOverflowLocked(key, now)
	l.incrementLocked(key, now)
	return true, false
}

// reserve atomically verifies that key is under maxAttempts and increments its counter
// before slow verification runs, eliminating concurrent TOCTOU rate-limit bypasses without
// imposing a global cross-IP lockout.
func (l *attemptLimiter) reserve(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if entry, ok := l.entries[key]; ok {
		if !now.Before(entry.resetAt) {
			delete(l.entries, key)
		} else if entry.failures >= l.maxAttempts {
			return false
		}
	}
	l.evictOverflowLocked(key, now)
	l.incrementLocked(key, now)
	return true
}

func (l *attemptLimiter) evictOverflowLocked(keepKey string, now time.Time) {
	// Bound map size by evicting expired or earliest-expiring entries rather than wiping active lockouts.
	if len(l.entries) < maxLimiterEntries {
		return
	}
	for k, v := range l.entries {
		if !now.Before(v.resetAt) {
			delete(l.entries, k)
		}
	}
	for len(l.entries) >= maxLimiterEntries {
		var evictKey string
		var earliest time.Time
		for k, v := range l.entries {
			if k == keepKey {
				continue
			}
			if evictKey == "" || v.resetAt.Before(earliest) {
				evictKey = k
				earliest = v.resetAt
			}
		}
		if evictKey == "" {
			break
		}
		delete(l.entries, evictKey)
	}
}

func (l *attemptLimiter) incrementLocked(key string, now time.Time) {
	entry, ok := l.entries[key]
	if !ok || !now.Before(entry.resetAt) {
		l.entries[key] = attemptWindow{
			failures: 1,
			resetAt:  now.Add(l.window),
		}
		return
	}
	entry.failures++
	l.entries[key] = entry
}

func (l *attemptLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}
