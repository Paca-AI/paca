package plugin

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Fixed bounds on what one host call may keep or log. A plugin cannot read back
// a value larger than its host response buffer (1 MiB) anyway.
const (
	maxPluginKeyBytes   = 1024
	maxPluginValueBytes = 1024 * 1024
	// maxPluginCacheTTL also replaces "no expiry": cached data is by
	// definition recomputable.
	maxPluginCacheTTL = 30 * 24 * time.Hour
	maxPluginLogBytes = 8 * 1024
	// storageRowOverhead is added per plugin_kv row, so that millions of tiny
	// rows count against the storage quota too.
	storageRowOverhead = 64
)

// pluginLogger writes a plugin's own log lines, cut to maxPluginLogBytes and
// limited to perSecond lines (with a burst of ten seconds' worth). perSecond 0
// means no limit.
type pluginLogger struct {
	log       *slog.Logger
	plugin    string
	perSecond float64
	now       func() time.Time

	mu      sync.Mutex
	tokens  float64
	last    time.Time
	dropped int
}

func newPluginLogger(log *slog.Logger, plugin string, perSecond int) *pluginLogger {
	return &pluginLogger{
		log: log, plugin: plugin, perSecond: float64(perSecond), now: time.Now,
		tokens: float64(perSecond) * 10,
	}
}

// allow spends one line of the budget. It also returns how many lines were
// dropped since the last allowed one.
func (l *pluginLogger) allow() (ok bool, dropped int) {
	if l.perSecond <= 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if !l.last.IsZero() {
		l.tokens = min(l.tokens+now.Sub(l.last).Seconds()*l.perSecond, l.perSecond*10)
	}
	l.last = now
	if l.tokens < 1 {
		l.dropped++
		return false, 0
	}
	l.tokens--
	dropped, l.dropped = l.dropped, 0
	return true, dropped
}

func (l *pluginLogger) write(ctx context.Context, level slog.Level, msg string) {
	if !l.log.Enabled(ctx, level) {
		return
	}
	ok, dropped := l.allow()
	if !ok {
		return
	}
	if dropped > 0 {
		l.log.Warn("plugin log lines dropped: rate limit reached", "plugin", l.plugin, "dropped", dropped)
	}
	if len(msg) > maxPluginLogBytes {
		msg = strings.ToValidUTF8(msg[:maxPluginLogBytes], "") + "… (truncated)"
	}
	l.log.Log(ctx, level, msg, "plugin", l.plugin)
}
