// Package audit records authorization decisions, reevaluations, rejections,
// and enforcement outcomes bound to (V_c, V_p) (plan §8.2, §14.2).
package audit

import (
	"encoding/json"
	"io"
	"sync"
	"time"
)

type Entry struct {
	Timestamp      time.Time `json:"timestamp"`
	EventType      string    `json:"event_type"`
	SessionID      string    `json:"session_id"`
	RequestID      string    `json:"request_id,omitempty"`
	SubjectID      string    `json:"subject_id,omitempty"`
	ResourceID     string    `json:"resource_id,omitempty"`
	Operation      string    `json:"operation,omitempty"`
	Decision       string    `json:"decision"`
	Reason         string    `json:"reason,omitempty"`
	Mode           string    `json:"mode,omitempty"`
	Outcome        string    `json:"outcome,omitempty"`
	ContextVersion uint64    `json:"context_version"`
	PolicyVersion  uint64    `json:"policy_version"`
	Risk           float64   `json:"risk,omitempty"`
	RiskAvailable  bool      `json:"risk_available"`
	Coverage       float64   `json:"coverage"`
	Evaluations    int       `json:"evaluations,omitempty"`
	SolverNs       int64     `json:"solver_ns,omitempty"`
}

type Logger interface {
	Log(Entry)
}

// NopLogger discards audit entries (useful for isolated load benchmarks without I/O overhead).
type NopLogger struct{}

func (NopLogger) Log(Entry) {}

// MemoryLogger stores entries in memory safely across concurrent goroutines.
type MemoryLogger struct {
	mu      sync.Mutex
	entries []Entry
}

func NewMemoryLogger() *MemoryLogger { return &MemoryLogger{} }

func (l *MemoryLogger) Log(e Entry) {
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	}
	l.mu.Lock()
	l.entries = append(l.entries, e)
	l.mu.Unlock()
}

func (l *MemoryLogger) Entries() []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Entry, len(l.entries))
	copy(out, l.entries)
	return out
}

// JSONLLogger writes one JSON object per line to an io.Writer.
type JSONLLogger struct {
	mu  sync.Mutex
	enc *json.Encoder
}

func NewJSONLLogger(w io.Writer) *JSONLLogger {
	return &JSONLLogger{enc: json.NewEncoder(w)}
}

func (l *JSONLLogger) Log(e Entry) {
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	}
	l.mu.Lock()
	_ = l.enc.Encode(e)
	l.mu.Unlock()
}
