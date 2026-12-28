package storage

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const (
	r2SnapshotMagic   = "VAZYENC1"
	r2SnapshotVersion = uint32(1)
	r2SnapshotAAD     = "r2_snapshot|1|vazy.db"
	r2MaxSnapshotSize = 512 << 20 // 512 MiB safety cap
)

var (
	// ErrSnapshotCorrupt indicates the downloaded R2 snapshot failed envelope or GCM verification.
	ErrSnapshotCorrupt = errors.New("r2 snapshot envelope or authentication failed")
)

// R2Syncer manages encrypted SQLite snapshot restoration on boot and periodic/shutdown flushes
// to Cloudflare R2 via the R2StateGateway endpoint (no-op when endpoint is empty).
type R2Syncer struct {
	endpoint string
	interval time.Duration
	dbPath   string
	aead     cipher.AEAD
	client   *http.Client
	logger   *slog.Logger

	mu              sync.Mutex
	db              *DB
	lastSyncedEpoch uint64
}

// NewR2Syncer initializes an R2Syncer. If endpoint is empty, sync operations are no-ops.
func NewR2Syncer(endpoint string, interval time.Duration, dbPath string, masterKey []byte, logger *slog.Logger) (*R2Syncer, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if len(masterKey) < 32 {
		return nil, errors.New("masterKey must be at least 32 bytes")
	}
	if interval <= 0 {
		interval = 30 * time.Second
	}

	derivedKey, err := hkdf.Key(sha256.New, masterKey, nil, "vazy-r2-snapshot-v1", 32)
	if err != nil {
		return nil, fmt.Errorf("derive r2 snapshot key: %w", err)
	}
	block, err := aes.NewCipher(derivedKey)
	if err != nil {
		return nil, fmt.Errorf("create r2 snapshot cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create r2 snapshot GCM: %w", err)
	}

	return &R2Syncer{
		endpoint: endpoint,
		interval: interval,
		dbPath:   filepath.Clean(dbPath),
		aead:     aead,
		client: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		logger: logger,
	}, nil
}

// Enabled reports whether R2 snapshot sync is configured.
func (s *R2Syncer) Enabled() bool {
	return s != nil && s.endpoint != ""
}

// AttachDB attaches the opened database handle so periodic sync and FlushNow can snapshot it.
func (s *R2Syncer) AttachDB(db *DB) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.db = db
	if db != nil {
		s.lastSyncedEpoch = db.WriteEpoch()
	}
}

// RestoreOnBoot downloads and verifies the encrypted SQLite snapshot before opening SQLite.
// Returns nil on 404 (fresh install); fails fast on tampered ciphertext or unexpected HTTP/IO errors.
func (s *R2Syncer) RestoreOnBoot(ctx context.Context) error {
	if !s.Enabled() {
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoint, nil)
	if err != nil {
		return fmt.Errorf("build r2 restore request: %w", err)
	}
	if gwTok := os.Getenv("VAZY_R2_GATEWAY_TOKEN"); gwTok != "" {
		req.Header.Set("Authorization", "Bearer "+gwTok)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("fetch r2 snapshot: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusNotFound {
		s.logger.Info("no existing R2 snapshot found; starting fresh database")
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("r2 restore failed with HTTP %d", resp.StatusCode)
	}

	envelope, err := io.ReadAll(io.LimitReader(resp.Body, r2MaxSnapshotSize+1))
	if err != nil {
		return fmt.Errorf("read r2 snapshot: %w", err)
	}
	if len(envelope) > r2MaxSnapshotSize {
		return fmt.Errorf("%w: snapshot exceeds %d bytes", ErrSnapshotCorrupt, r2MaxSnapshotSize)
	}

	plaintextDB, err := s.openEnvelope(envelope)
	if err != nil {
		return err
	}

	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(s.dbPath + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove stale %s file: %w", suffix, err)
		}
	}

	if err := writeFileAtomic(s.dbPath, plaintextDB); err != nil {
		return fmt.Errorf("write restored database: %w", err)
	}
	s.logger.Info("restored encrypted SQLite snapshot from R2", slog.Int("bytes", len(plaintextDB)))
	return nil
}

// FlushNow snapshots the attached SQLite database, encrypts it in VAZYENC1 format, and uploads to R2.
func (s *R2Syncer) FlushNow(ctx context.Context) error {
	if !s.Enabled() {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return errors.New("cannot flush R2 snapshot before database is attached")
	}

	epoch := s.db.WriteEpoch()

	tmpDir, err := os.MkdirTemp("", "vazy-snap-*")
	if err != nil {
		return fmt.Errorf("create temp snapshot dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	tmpPath := filepath.Join(tmpDir, "snap.db")

	if err := s.db.SnapshotToFile(ctx, tmpPath); err != nil {
		return err
	}

	envelope, err := s.sealEnvelopeFromFile(filepath.Clean(tmpPath))
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, s.endpoint, bytes.NewReader(envelope))
	if err != nil {
		return fmt.Errorf("build r2 upload request: %w", err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Vazy-Snapshot-Epoch", strconv.FormatUint(epoch, 10))
	if gwTok := os.Getenv("VAZY_R2_GATEWAY_TOKEN"); gwTok != "" {
		req.Header.Set("Authorization", "Bearer "+gwTok)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("upload r2 snapshot: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("r2 snapshot upload failed with HTTP %d", resp.StatusCode)
	}

	s.lastSyncedEpoch = epoch
	return nil
}

// Run periodically flushes dirty database state until ctx is cancelled.
func (s *R2Syncer) Run(ctx context.Context) {
	if !s.Enabled() {
		return
	}
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			db := s.db
			last := s.lastSyncedEpoch
			s.mu.Unlock()
			if db == nil || db.WriteEpoch() == last {
				continue
			}
			if err := s.FlushNow(ctx); err != nil {
				s.logger.Error("periodic R2 snapshot sync failed", slog.Any("error", err))
			}
		}
	}
}

// sealEnvelopeFromFile reads tmpPath into a single pre-sized buffer and encrypts in-place,
// halving peak heap allocation during periodic R2 flushes.
func (s *R2Syncer) sealEnvelopeFromFile(path string) ([]byte, error) {
	f, err := os.Open(path) // #nosec G304 -- internal caller-created temp snapshot path
	if err != nil {
		return nil, fmt.Errorf("open temp snapshot: %w", err)
	}
	defer func() { _ = f.Close() }()

	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat temp snapshot: %w", err)
	}
	size := fi.Size()
	if size < 0 || size > r2MaxSnapshotSize {
		return nil, fmt.Errorf("temp snapshot size %d out of bounds", size)
	}

	nonceSize := s.aead.NonceSize()
	nonce := make([]byte, nonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate snapshot nonce: %w", err)
	}

	headerLen := len(r2SnapshotMagic) + 4 + nonceSize
	buf := make([]byte, headerLen+int(size), headerLen+int(size)+s.aead.Overhead())
	copy(buf[0:8], r2SnapshotMagic)
	binary.BigEndian.PutUint32(buf[8:12], r2SnapshotVersion)
	copy(buf[12:12+nonceSize], nonce)

	if _, err := io.ReadFull(f, buf[headerLen:]); err != nil {
		return nil, fmt.Errorf("read temp snapshot: %w", err)
	}
	return s.aead.Seal(buf[:headerLen], nonce, buf[headerLen:], []byte(r2SnapshotAAD)), nil
}

func (s *R2Syncer) openEnvelope(envelope []byte) ([]byte, error) {
	nonceSize := s.aead.NonceSize()
	headerLen := len(r2SnapshotMagic) + 4 + nonceSize
	if len(envelope) < headerLen+s.aead.Overhead() {
		return nil, fmt.Errorf("%w: truncated snapshot", ErrSnapshotCorrupt)
	}
	if string(envelope[0:8]) != r2SnapshotMagic {
		return nil, fmt.Errorf("%w: invalid magic header", ErrSnapshotCorrupt)
	}
	version := binary.BigEndian.Uint32(envelope[8:12])
	if version != r2SnapshotVersion {
		return nil, fmt.Errorf("%w: unsupported version %d", ErrSnapshotCorrupt, version)
	}

	nonce := envelope[12 : 12+nonceSize]
	ciphertext := envelope[headerLen:]
	// Decrypt in-place into the caller-owned envelope buffer to halve peak restore memory.
	plaintext, err := s.aead.Open(ciphertext[:0], nonce, ciphertext, []byte(r2SnapshotAAD))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSnapshotCorrupt, err)
	}
	return plaintext, nil
}

func writeFileAtomic(dstPath string, data []byte) error {
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(dstPath)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}
