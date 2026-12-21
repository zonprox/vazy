package zalobot

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"log/slog"
	"time"
)

const (
	defaultPollTimeoutSec = 30
	minPollBackoff        = 1 * time.Second
	maxPollBackoff        = 30 * time.Second
)

// Poller runs the mutually exclusive Long Polling loop for one Official Zalo Bot.
type Poller struct {
	botID   string
	token   string
	client  *Client
	logger  *slog.Logger
	onBatch func(ctx context.Context, updates []Update)
	onQuota func(ctx context.Context)
	onError func(ctx context.Context, err error)
}

// NewPoller constructs a Long Polling loop for botID.
func NewPoller(
	botID string,
	token string,
	client *Client,
	logger *slog.Logger,
	onBatch func(ctx context.Context, updates []Update),
	onQuota func(ctx context.Context),
	onError func(ctx context.Context, err error),
) *Poller {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Poller{
		botID:   botID,
		token:   token,
		client:  client,
		logger:  logger,
		onBatch: onBatch,
		onQuota: onQuota,
		onError: onError,
	}
}

// Run clears any prior webhook via deleteWebhook and continuously long-polls getUpdates.
// HTTP/API 408 (ErrIdleTimeout) is treated as a normal idle cycle; 429 triggers onQuota and stops;
// 503/transient errors apply jittered exponential backoff.
func (p *Poller) Run(ctx context.Context) {
	if err := p.client.DeleteWebhook(ctx, p.token); err != nil && ctx.Err() == nil {
		p.logger.Warn("zalobot deleteWebhook before polling failed", "bot_id", p.botID, "error", err)
	}

	var offset int64
	backoff := minPollBackoff

	for {
		if ctx.Err() != nil {
			return
		}

		updates, err := p.client.GetUpdates(ctx, p.token, GetUpdatesRequest{
			Timeout: defaultPollTimeoutSec,
			Offset:  offset,
		})
		if ctx.Err() != nil {
			return
		}

		switch {
		case err == nil:
			backoff = minPollBackoff
			if len(updates) > 0 {
				for _, u := range updates {
					if u.Message != nil && u.Message.Date >= offset {
						offset = u.Message.Date + 1
					}
				}
				if p.onBatch != nil {
					p.onBatch(ctx, updates)
				}
			}

		case errors.Is(err, ErrIdleTimeout):
			// 408 is the expected idle cycle for Zalo Bot getUpdates long polling.
			backoff = minPollBackoff

		case errors.Is(err, ErrQuotaExceeded):
			p.logger.Warn("zalobot hit 429 quota limit; pausing poller", "bot_id", p.botID)
			if p.onQuota != nil {
				p.onQuota(ctx)
			}
			return

		default:
			if p.onError != nil {
				p.onError(ctx, err)
			}
			wait := jitterDuration(backoff)
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			backoff = min(backoff*2, maxPollBackoff)
		}
	}
}

func jitterDuration(base time.Duration) time.Duration {
	if base <= 0 {
		return 0
	}
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return base
	}
	quarter := max(uint64(base/4), 1)
	jitter := binary.LittleEndian.Uint64(raw[:]) % quarter
	return base + time.Duration(jitter) // #nosec G115 -- jitter < base/4 <= maxPollBackoff
}
