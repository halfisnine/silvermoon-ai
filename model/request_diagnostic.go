package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type RequestDiagnosticRecord struct {
	RequestID    string `gorm:"primaryKey;size:128"`
	TraceID      string `gorm:"size:128;index"`
	StartedAt    int64  `gorm:"index"`
	Summary      string `gorm:"size:131072"`
	SummaryBytes int64
}
type RequestDiagnosticBody struct {
	RequestID string `gorm:"primaryKey;size:128"`
	Data      []byte
}
type RequestDiagnosticLink struct {
	ID        string `gorm:"primaryKey;size:64"`
	RequestID string `gorm:"size:128;index"`
	PeerID    string `gorm:"size:128;index"`
}
type RequestDiagnosticBudget struct {
	ID           int `gorm:"primaryKey;autoIncrement:false"`
	SummaryLimit int64
	BodyLimit    int64
	SummaryUsed  int64
	BodyUsed     int64
}

type RequestDiagnosticStore struct{ db *gorm.DB }

func NewRequestDiagnosticStore(db *gorm.DB, summaryLimit, bodyLimit int64) (*RequestDiagnosticStore, error) {
	if summaryLimit < 1 || bodyLimit < 1 {
		return nil, errors.New("invalid diagnostic budget")
	}
	db = db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	if e := db.AutoMigrate(&RequestDiagnosticRecord{}, &RequestDiagnosticBody{}, &RequestDiagnosticLink{}, &RequestDiagnosticBudget{}); e != nil {
		return nil, e
	}
	budget := RequestDiagnosticBudget{ID: 1, SummaryLimit: summaryLimit, BodyLimit: bodyLimit}
	if e := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&budget).Error; e != nil {
		return nil, e
	}
	// Configuration changes are explicit on startup; existing usage is retained.
	if e := db.Model(&RequestDiagnosticBudget{}).Where("id = ?", 1).Updates(map[string]any{"summary_limit": summaryLimit, "body_limit": bodyLimit}).Error; e != nil {
		return nil, e
	}
	return &RequestDiagnosticStore{db: db}, nil
}
func (s *RequestDiagnosticStore) Save(ctx context.Context, d common.Diagnostic) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var budget RequestDiagnosticBudget
		// SQLite serializes this no-op write; other SQL engines acquire the same budget row lock.
		if e := tx.Model(&RequestDiagnosticBudget{}).Where("id = ?", 1).UpdateColumn("summary_used", gorm.Expr("summary_used + 0")).Error; e != nil {
			return e
		}
		var exists int64
		if e := tx.Model(&RequestDiagnosticRecord{}).Where("request_id = ?", d.RequestID).Count(&exists).Error; e != nil {
			return e
		}
		if exists > 0 {
			return nil
		}
		if e := tx.First(&budget, 1).Error; e != nil {
			return e
		}
		bodyBytes := int64(0)
		if d.Inbound.State == "pending" {
			if d.Inbound.OriginalBytes > common.DiagnosticBodyLimit || d.Inbound.OriginalBytes < 0 || len(d.Inbound.Data) > common.DiagnosticBodyLimit+(64<<10) || len(d.Inbound.Data) == 0 || d.Inbound.Encoding != "gzip" {
				return errors.New("invalid diagnostic body")
			}
			if budget.BodyUsed+int64(len(d.Inbound.Data)) > budget.BodyLimit {
				d.Inbound.State = "storage_budget"
				d.Inbound.Data = nil
			} else {
				if e := tx.Create(&RequestDiagnosticBody{RequestID: d.RequestID, Data: d.Inbound.Data}).Error; e != nil {
					return e
				}
				bodyBytes = int64(len(d.Inbound.Data))
				d.Inbound.State = "stored"
			}
		}
		raw, e := common.Marshal(d)
		if e != nil {
			return e
		}
		if len(raw) > 128<<10 || budget.SummaryUsed+int64(len(raw)) > budget.SummaryLimit {
			return errors.New("diagnostic summary budget exhausted")
		}
		at, e := time.Parse(time.RFC3339Nano, d.StartedAt)
		if e != nil {
			return e
		}
		if e = tx.Create(&RequestDiagnosticRecord{RequestID: d.RequestID, TraceID: d.TraceID, StartedAt: at.UnixMicro(), Summary: string(raw), SummaryBytes: int64(len(raw))}).Error; e != nil {
			return e
		}
		for _, peer := range d.PeerRequestIDs {
			if common.DiagnosticID(peer) == "" {
				continue
			}
			link := RequestDiagnosticLink{ID: commonDiagnosticLinkID(d.RequestID, peer), RequestID: d.RequestID, PeerID: peer}
			if e = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&link).Error; e != nil {
				return e
			}
		}
		return tx.Model(&RequestDiagnosticBudget{}).Where("id = ?", 1).Updates(map[string]any{"summary_used": gorm.Expr("summary_used + ?", len(raw)), "body_used": gorm.Expr("body_used + ?", bodyBytes)}).Error
	})
}
func (s *RequestDiagnosticStore) Query(ctx context.Context, id string) ([]common.Diagnostic, error) {
	var rows []RequestDiagnosticRecord
	links := s.db.Model(&RequestDiagnosticLink{}).Select("request_id").Where("peer_id = ?", id)
	e := s.db.WithContext(ctx).Where("request_id = ? OR trace_id = ? OR request_id IN (?)", id, id, links).Order("started_at asc").Limit(101).Find(&rows).Error
	if e != nil {
		return nil, e
	}
	if len(rows) > 100 {
		return nil, errors.New("ambiguous diagnostic correlation")
	}
	out := []common.Diagnostic{}
	for _, row := range rows {
		if row.StartedAt <= time.Now().Add(-7*24*time.Hour).UnixMicro() {
			continue
		}
		var d common.Diagnostic
		if e = common.UnmarshalJsonStr(row.Summary, &d); e != nil {
			return nil, e
		}
		out = append(out, d)
	}
	if len(out) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return out, nil
}
func (s *RequestDiagnosticStore) Body(ctx context.Context, id string) ([]byte, error) {
	var row RequestDiagnosticRecord
	if e := s.db.WithContext(ctx).Where("request_id = ?", id).First(&row).Error; e != nil {
		return nil, e
	}
	if row.StartedAt <= time.Now().Add(-7*24*time.Hour).UnixMicro() {
		return nil, gorm.ErrRecordNotFound
	}
	var d common.Diagnostic
	if e := common.UnmarshalJsonStr(row.Summary, &d); e != nil {
		return nil, e
	}
	if d.Inbound.State != "stored" {
		return nil, gorm.ErrRecordNotFound
	}
	var body RequestDiagnosticBody
	if e := s.db.WithContext(ctx).Where("request_id = ?", id).First(&body).Error; e != nil {
		return nil, e
	}
	d.Inbound.Data = body.Data
	return common.DecodeDiagnosticBody(d.Inbound)
}
func (s *RequestDiagnosticStore) Cleanup(ctx context.Context, now time.Time) (int, error) {
	count := 0
	e := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if e := tx.Model(&RequestDiagnosticBudget{}).Where("id = ?", 1).UpdateColumn("summary_used", gorm.Expr("summary_used + 0")).Error; e != nil {
			return e
		}
		var rows []RequestDiagnosticRecord
		if e := tx.Where("started_at <= ?", now.Add(-7*24*time.Hour).UnixMicro()).Order("started_at asc").Limit(200).Find(&rows).Error; e != nil {
			return e
		}
		for _, row := range rows {
			var b RequestDiagnosticBody
			bodyBytes := 0
			e := tx.Where("request_id = ?", row.RequestID).First(&b).Error
			if e != nil && !errors.Is(e, gorm.ErrRecordNotFound) {
				return e
			}
			bodyBytes = len(b.Data)
			for _, v := range []any{&RequestDiagnosticBody{}, &RequestDiagnosticLink{}, &RequestDiagnosticRecord{}} {
				if e = tx.Where("request_id = ?", row.RequestID).Delete(v).Error; e != nil {
					return e
				}
			}
			if e = tx.Model(&RequestDiagnosticBudget{}).Where("id = ?", 1).Updates(map[string]any{"summary_used": gorm.Expr("summary_used - ?", row.SummaryBytes), "body_used": gorm.Expr("body_used - ?", bodyBytes)}).Error; e != nil {
				return e
			}
			count++
		}
		return nil
	})
	return count, e
}

// The sink is installed once at application startup; requests only enqueue bounded compressed data.
var DiagnosticSink *RequestDiagnosticSink

type RequestDiagnosticSink struct {
	Store       *RequestDiagnosticStore
	mu          sync.Mutex
	closed      bool
	queue       chan common.Diagnostic
	done        chan struct{}
	queuedBytes atomic.Int64
	Failures    atomic.Uint64
	Dropped     atomic.Uint64
}

func NewRequestDiagnosticSink(store *RequestDiagnosticStore) *RequestDiagnosticSink {
	s := &RequestDiagnosticSink{Store: store, queue: make(chan common.Diagnostic, 256), done: make(chan struct{})}
	go s.run()
	return s
}
func (s *RequestDiagnosticSink) Submit(d common.Diagnostic) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		s.Dropped.Add(1)
		return
	}
	n := int64(len(d.Inbound.Data))
	if s.queuedBytes.Load()+n > 16<<20 {
		d.Inbound.Data = nil
		d.Inbound.State = "queue_budget"
		n = 0
	}
	select {
	case s.queue <- d:
		s.queuedBytes.Add(n)
	default:
		s.Dropped.Add(1)
	}
}
func (s *RequestDiagnosticSink) run() {
	defer close(s.done)
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		select {
		case d, ok := <-s.queue:
			if !ok {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			e := s.Store.Save(ctx, d)
			cancel()
			s.queuedBytes.Add(-int64(len(d.Inbound.Data)))
			if e != nil {
				s.Failures.Add(1)
				common.SysError(common.LogText("request diagnostic persistence failed: request_id=%s", d.RequestID))
			}
		case <-timer.C:
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			n, e := s.Store.Cleanup(ctx, time.Now())
			cancel()
			if e != nil {
				s.Failures.Add(1)
			}
			delay := time.Hour
			if e != nil || n == 200 {
				delay = time.Minute
			}
			timer.Reset(delay)
		}
	}
}
func (s *RequestDiagnosticSink) Close(ctx context.Context) error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.queue)
	}
	s.mu.Unlock()
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func commonDiagnosticLinkID(id, peer string) string {
	h := sha256.Sum256([]byte(id + "\x00" + peer))
	return hex.EncodeToString(h[:])
}
