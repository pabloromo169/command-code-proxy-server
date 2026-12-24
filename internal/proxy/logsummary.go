package proxy

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"time"
	_ "time/tzdata" // embed zoneinfo so named zones work in the Alpine image

	"github.com/google/uuid"
)

// SummaryInfo carries the fields that handlers add to the single summary line.
// The middleware creates it; HandleChatCompletions fills in the model and key.
type SummaryInfo struct {
	ID      string
	Model   string
	KeyMask string
}

// NewSummaryInfo returns a fresh summary with a short random request ID.
func NewSummaryInfo() *SummaryInfo {
	return &SummaryInfo{ID: strings.ReplaceAll(uuid.New().String(), "-", "")[:8]}
}

type summaryContextKey struct{}

// WithSummary attaches a SummaryInfo to a request context.
func WithSummary(ctx context.Context, info *SummaryInfo) context.Context {
	return context.WithValue(ctx, summaryContextKey{}, info)
}

// SummaryFromContext returns the SummaryInfo attached to a request, if any.
func SummaryFromContext(ctx context.Context) *SummaryInfo {
	info, _ := ctx.Value(summaryContextKey{}).(*SummaryInfo)
	return info
}

var logTimezoneValue atomic.Value

func SetLogTimezone(name string) { logTimezoneValue.Store(resolveTimezone(name)) }

func resolveTimezone(name string) *time.Location {
	n := strings.TrimSpace(name)
	if n == "" || strings.EqualFold(n, "Local") {
		return time.Local
	}
	if loc, err := time.LoadLocation(n); err == nil {
		return loc
	}
	if strings.HasPrefix(n, "+") || strings.HasPrefix(n, "-") {
		sign := 1
		if n[0] == '-' {
			sign = -1
		}
		var h, m int
		if _, err := fmt.Sscanf(n[1:], "%d:%d", &h, &m); err == nil && h >= 0 && h < 24 && m >= 0 && m < 60 {
			return time.FixedZone(n, sign*(h*3600+m*60))
		}
	}
	return time.Local
}

func logLocation() *time.Location {
	if v := logTimezoneValue.Load(); v != nil {
		if loc, ok := v.(*time.Location); ok && loc != nil {
			return loc
		}
	}
	return time.Local
}

const (
	ansiReset  = "\x1b[0m"
	ansiDim    = "\x1b[2m"
	ansiRed    = "\x1b[31m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiCyan   = "\x1b[36m"
)

func stderrIsTTY() bool {
	fi, err := os.Stderr.Stat()
	return err == nil && (fi.Mode()&os.ModeCharDevice) != 0
}

func paint(value, color string, tty bool) string {
	if !tty {
		return value
	}
	return color + value + ansiReset
}

// Summary contains the data needed for the one-line-per-request log.
type Summary struct {
	Started time.Time
	Method  string
	Path    string
	Status  int
	IP      string
	Info    *SummaryInfo
}

// LogSummary writes exactly one readable line per request to stderr.
func LogSummary(s Summary) {
	ts := time.Now().In(logLocation()).Format("2006-01-02T15:04:05Z07:00")

	level, levelColor := "INFO", ansiGreen
	if s.Status >= 500 {
		level, levelColor = "ERROR", ansiRed
	} else if s.Status >= 400 {
		level, levelColor = "ERROR", ansiYellow
	}
	statusColor := ansiGreen
	if s.Status >= 500 {
		statusColor = ansiRed
	} else if s.Status >= 400 {
		statusColor = ansiYellow
	}

	id, model, key := "-", "-", "-"
	if s.Info != nil {
		if s.Info.ID != "" {
			id = s.Info.ID
		}
		if s.Info.Model != "" {
			model = s.Info.Model
		}
		if s.Info.KeyMask != "" {
			key = s.Info.KeyMask
		}
	}

	tty := stderrIsTTY()
	line := fmt.Sprintf(
		"%s %s req=%s %s %s model=%s status=%s dur=%.3fs ip=%s key=%s",
		paint(ts, ansiDim, tty),
		paint(level, levelColor, tty),
		paint(id, ansiCyan, tty),
		s.Method,
		s.Path,
		model,
		paint(fmt.Sprintf("%d", s.Status), statusColor, tty),
		time.Since(s.Started).Seconds(),
		s.IP,
		key,
	)
	fmt.Fprintln(os.Stderr, line)
}
