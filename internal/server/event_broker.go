package server

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"vazy/internal/ai"
)

const (
	eventRingCapacity     = 1024
	eventSubscriberBuffer = 64
	attrKeyReason         = "reason"
)

// RealtimeWireEvent is the canonical wire envelope emitted over WebSocket and SSE streams.
type RealtimeWireEvent struct {
	Seq       uint64         `json:"seq,omitempty"`
	Type      string         `json:"type"`
	AccountID string         `json:"account_id,omitempty"`
	Timestamp int64          `json:"timestamp"`
	Payload   map[string]any `json:"payload"`
}

type ringRecord struct {
	seq uint64
	raw []byte
}

type eventSubscriber struct {
	send        chan ringRecord
	sessionHash string
	cancel      context.CancelFunc
}

type brokerSubscription struct {
	sub          *eventSubscriber
	epoch        string
	oldestSeq    uint64
	latestSeq    uint64
	replay       []ringRecord
	resyncReason string
}

// EventBroker manages a monotonic event sequence, a 1024-event circular ring buffer,
// and non-blocking fan-out to active WebSocket and SSE subscribers.
type EventBroker struct {
	logger *slog.Logger
	epoch  string

	subCount  atomic.Int64
	mu        sync.RWMutex
	latestSeq uint64
	ring      [eventRingCapacity]ringRecord
	head      int
	count     int
	subs      map[*eventSubscriber]struct{}
}

// NewEventBroker constructs an EventBroker with a fresh process epoch and empty ring buffer.
func NewEventBroker(logger *slog.Logger) *EventBroker {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &EventBroker{
		logger: logger,
		epoch:  uuid.NewV7().String(),
		subs:   make(map[*eventSubscriber]struct{}),
	}
}

// Epoch returns the unique server broker epoch generated at startup.
func (b *EventBroker) Epoch() string {
	return b.epoch
}

// ActiveClients returns the current number of active WS and SSE subscribers.
func (b *EventBroker) ActiveClients() int64 {
	return b.subCount.Load()
}

// BrokerStats captures read-only ring buffer and sequence metrics for EventBroker.
type BrokerStats struct {
	Capacity      int
	BufferedCount int
	LatestSeq     uint64
	OldestSeq     uint64
}

// LatestSeq returns the latest assigned monotonic event sequence number.
func (b *EventBroker) LatestSeq() uint64 {
	b.mu.RLock()
	seq := b.latestSeq
	b.mu.RUnlock()
	return seq
}

// SnapshotStats returns a read-only telemetry snapshot of the replay ring buffer.
func (b *EventBroker) SnapshotStats() BrokerStats {
	if b == nil {
		return BrokerStats{}
	}
	b.mu.RLock()
	latestSeq := b.latestSeq
	count := b.count
	var oldestSeq uint64
	if b.count > 0 {
		oldestSeq = b.ring[b.head].seq
	}
	b.mu.RUnlock()
	return BrokerStats{
		Capacity:      eventRingCapacity,
		BufferedCount: count,
		LatestSeq:     latestSeq,
		OldestSeq:     oldestSeq,
	}
}

// Broadcast assigns a monotonic sequence number, stores the serialized event in the ring buffer
// (even when zero subscribers are connected), and dispatches non-blockingly to live subscribers.
func (b *EventBroker) Broadcast(ev ai.RealtimeEvent) {
	if ev.Timestamp == 0 {
		ev.Timestamp = time.Now().UTC().UnixMilli()
	}
	if ev.Payload == nil {
		ev.Payload = map[string]any{}
	}

	// Pre-marshal the payload outside b.mu so slow JSON encoding never stalls other publishers
	// or subscriber registration, then wrap with the assigned monotonic sequence number.
	payloadRaw, err := json.Marshal(ev.Payload)
	if err != nil {
		b.logger.Warn("failed to marshal realtime event payload", "type", ev.Type, "error", err)
		return
	}

	type wireEventEnvelope struct {
		Seq       uint64         `json:"seq"`
		Type      string         `json:"type"`
		AccountID string         `json:"account_id,omitempty"`
		Timestamp int64          `json:"timestamp"`
		Payload   jsontext.Value `json:"payload"`
	}

	b.mu.Lock()
	seq := b.latestSeq + 1
	raw, err := json.Marshal(wireEventEnvelope{
		Seq:       seq,
		Type:      ev.Type,
		AccountID: ev.AccountID,
		Timestamp: ev.Timestamp,
		Payload:   jsontext.Value(payloadRaw),
	})
	if err != nil {
		b.mu.Unlock()
		b.logger.Warn("failed to marshal realtime event", "type", ev.Type, "error", err)
		return
	}

	rec := ringRecord{seq: seq, raw: raw}
	if b.count < eventRingCapacity {
		idx := (b.head + b.count) % eventRingCapacity
		b.ring[idx] = rec
		b.count++
	} else {
		b.ring[b.head] = rec
		b.head = (b.head + 1) % eventRingCapacity
	}
	b.latestSeq = seq

	for sub := range b.subs {
		select {
		case sub.send <- rec:
		default:
			// Slow consumer; drop live frame rather than blocking the event pipeline.
		}
	}
	b.mu.Unlock()
}

// subscribe atomically snapshots matching replay frames (or detects a resync gap) and registers
// the subscriber under a single lock so no live events can be missed between replay and live delivery.
func (b *EventBroker) subscribe(
	afterSeq uint64,
	hasAfterSeq bool,
	clientEpoch string,
	sessionHash string,
	cancel context.CancelFunc,
) brokerSubscription {
	b.mu.Lock()
	latestSeq := b.latestSeq
	var oldestSeq uint64
	if b.count > 0 {
		oldestSeq = b.ring[b.head].seq
	}

	var resyncReason string
	switch {
	case clientEpoch != "" && clientEpoch != b.epoch:
		resyncReason = "server_restarted"
	case hasAfterSeq && afterSeq > latestSeq:
		resyncReason = "server_restarted"
	case hasAfterSeq && afterSeq > 0 && b.count > 0 && afterSeq < oldestSeq-1:
		resyncReason = "buffer_overflow"
	}

	var replay []ringRecord
	if resyncReason == "" && hasAfterSeq && b.count > 0 {
		for i := range b.count {
			rec := b.ring[(b.head+i)%eventRingCapacity]
			if rec.seq > afterSeq {
				replay = append(replay, rec)
			}
		}
	}

	sub := &eventSubscriber{
		send:        make(chan ringRecord, eventSubscriberBuffer),
		sessionHash: sessionHash,
		cancel:      cancel,
	}
	b.subs[sub] = struct{}{}
	b.subCount.Store(int64(len(b.subs)))
	b.mu.Unlock()

	return brokerSubscription{
		sub:          sub,
		epoch:        b.epoch,
		oldestSeq:    oldestSeq,
		latestSeq:    latestSeq,
		replay:       replay,
		resyncReason: resyncReason,
	}
}

// unsubscribe removes sub from active subscribers and closes its delivery channel.
func (b *EventBroker) unsubscribe(sub *eventSubscriber) {
	if sub == nil {
		return
	}
	b.mu.Lock()
	if _, ok := b.subs[sub]; ok {
		delete(b.subs, sub)
		b.subCount.Store(int64(len(b.subs)))
		close(sub.send)
	}
	b.mu.Unlock()
}

// enqueueSubscriber sends an ephemeral control frame (e.g. ws.pong) to a single subscriber
// while verifying membership under lock so sends never race with unsubscribe.
func (b *EventBroker) enqueueSubscriber(sub *eventSubscriber, raw []byte) {
	if sub == nil || len(raw) == 0 {
		return
	}
	b.mu.RLock()
	_, ok := b.subs[sub]
	if ok {
		select {
		case sub.send <- ringRecord{raw: raw}:
		default:
		}
	}
	b.mu.RUnlock()
}

// DisconnectSession immediately cancels all active WS and SSE streams bound to sessionHash.
func (b *EventBroker) DisconnectSession(sessionHash string) {
	if sessionHash == "" {
		return
	}
	b.mu.RLock()
	var cancels []context.CancelFunc
	for sub := range b.subs {
		if sub.sessionHash == sessionHash && sub.cancel != nil {
			cancels = append(cancels, sub.cancel)
		}
	}
	b.mu.RUnlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// DisconnectAll immediately cancels all active WS and SSE streams.
func (b *EventBroker) DisconnectAll() {
	b.mu.RLock()
	var cancels []context.CancelFunc
	for sub := range b.subs {
		if sub.cancel != nil {
			cancels = append(cancels, sub.cancel)
		}
	}
	b.mu.RUnlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func buildResyncEventBytes(sub brokerSubscription, requestedAfterSeq uint64) ([]byte, error) {
	return json.Marshal(RealtimeWireEvent{
		Type:      "system.resync_required",
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload: map[string]any{
			attrKeyReason:         sub.resyncReason,
			"requested_after_seq": requestedAfterSeq,
			"oldest_seq":          sub.oldestSeq,
			"latest_seq":          sub.latestSeq,
			"epoch":               sub.epoch,
		},
	})
}
