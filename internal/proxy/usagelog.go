package proxy

import (
	"encoding/json"
	"log"
	"os"
	"sync"
	"time"
)

// UsageRecord is a single JSONL line for token/cost analysis.
// It never contains API keys or message content.
type UsageRecord struct {
	Timestamp           string `json:"ts"`
	RequestID           string `json:"request_id"`
	Endpoint            string `json:"endpoint"`
	KeyFP               string `json:"key_fp,omitempty"`
	Model               string `json:"model"`
	MappedModel         string `json:"mapped_model"`
	Stream              bool   `json:"stream"`
	Status              int    `json:"status"`
	DurationMS          int64  `json:"duration_ms"`
	InputTokens         int    `json:"input_tokens"`
	OutputTokens        int    `json:"output_tokens"`
	CacheReadTokens     int    `json:"cache_read_tokens"`
	CacheCreationTokens int    `json:"cache_creation_tokens"`
	TotalTokens         int    `json:"total_tokens"`
	Error               string `json:"error,omitempty"`
}

type UsageLogger struct {
	path string
	mu   sync.Mutex
	f    *os.File
}

func NewUsageLogger(path string) (*UsageLogger, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	return &UsageLogger{path: path, f: f}, nil
}

func (l *UsageLogger) Write(rec UsageRecord) {
	if l == nil {
		return
	}
	if rec.Timestamp == "" {
		rec.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	data, err := json.Marshal(rec)
	if err != nil {
		log.Printf("[USAGE] marshal error: %v", err)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := l.f.Write(append(data, '\n')); err != nil {
		log.Printf("[USAGE] write error: %v", err)
	}
}

func (l *UsageLogger) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Close()
}
