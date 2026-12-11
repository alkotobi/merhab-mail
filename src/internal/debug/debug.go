package debug

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

type Level string

const (
	LevelDebug Level = "DEBUG"
	LevelInfo  Level = "INFO"
	LevelWarn  Level = "WARN"
	LevelError Level = "ERROR"
)

var (
	mu      sync.Mutex
	sink    io.Writer = os.Stdout
	level   Level     = LevelDebug
	verbose           = true
	inited            = false
)

func Init(component string) {
	mu.Lock()
	defer mu.Unlock()
	if inited {
		return
	}
	inited = true
	verbose = envBoolDefault("MERHAB_MAIL_VERBOSE", true)
	if envBool("MERHAB_MAIL_DEBUG") {
		verbose = true
		level = LevelDebug
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MERHAB_MAIL_LOG_LEVEL"))) {
	case "debug":
		level = LevelDebug
	case "info":
		level = LevelInfo
	case "warn", "warning":
		level = LevelWarn
	case "error":
		level = LevelError
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MERHAB_MAIL_LOG"))) {
	case "stderr":
		sink = os.Stderr
	case "stdout", "":
		sink = os.Stdout
	case "off", "none", "discard":
		sink = io.Discard
	default:
		sink = os.Stdout
	}
	_ = component
}

func Configure(w io.Writer, v bool, min Level) {
	mu.Lock()
	defer mu.Unlock()
	inited = true
	if w != nil {
		sink = w
	}
	verbose = v
	level = min
}

func Enabled() bool {
	mu.Lock()
	defer mu.Unlock()
	return verbose
}

func SetWriter(w io.Writer) {
	mu.Lock()
	defer mu.Unlock()
	if w != nil {
		sink = w
	}
}

func Log(where, format string, args ...any) {
	logf(LevelDebug, where, format, args...)
}

func Debug(where, format string, args ...any) {
	logf(LevelDebug, where, format, args...)
}

func Info(where, format string, args ...any) {
	logf(LevelInfo, where, format, args...)
}

func Warn(where, format string, args ...any) {
	logf(LevelWarn, where, format, args...)
}

func Error(where, format string, args ...any) {
	logf(LevelError, where, format, args...)
}

func logf(lvl Level, where, format string, args ...any) {
	mu.Lock()
	if !inited {
		// default init for packages/tests that call before cmd init
		inited = true
		verbose = envBoolDefault("MERHAB_MAIL_VERBOSE", true)
		if envBool("MERHAB_MAIL_DEBUG") {
			level = LevelDebug
		}
	}
	w := sink
	v := verbose
	min := level
	mu.Unlock()
	if !v || !levelEnabled(lvl, min) || w == nil {
		return
	}
	ts := time.Now().Format("2006-01-02T15:04:05.000Z07:00")
	msg := fmt.Sprintf(format, args...)
	line := fmt.Sprintf("%s [%s] %s: %s\n", ts, lvl, where, msg)
	mu.Lock()
	fmt.Fprint(w, line)
	mu.Unlock()
}

func levelEnabled(got, min Level) bool {
	rank := map[Level]int{LevelDebug: 1, LevelInfo: 2, LevelWarn: 3, LevelError: 4}
	return rank[got] >= rank[min]
}

func envBool(key string) bool {
	v := strings.TrimSpace(os.Getenv(key))
	return v != "" && v != "0" && v != "false" && v != "off" && v != "no"
}

func envBoolDefault(key string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}
