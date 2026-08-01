package logger

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Level represents log severity.
type Level string

const (
	DebugLevel Level = "debug"
	InfoLevel  Level = "info"
	WarnLevel  Level = "warn"
	ErrorLevel Level = "error"
)

// Logger writes structured JSON lines, rotated locally.
type Logger struct {
	mu     sync.Mutex
	out    io.Writer
	level  Level
	fields map[string]interface{}
}

// New creates a logger. If path is empty, logs to stdout.
func New(path string, level Level) (*Logger, error) {
	var out io.Writer = os.Stdout
	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0640)
		if err != nil {
			return nil, err
		}
		out = f
	}
	return &Logger{out: out, level: level, fields: make(map[string]interface{})}, nil
}

// With returns a new Logger with additional persistent fields.
func (l *Logger) With(fields map[string]interface{}) *Logger {
	l.mu.Lock()
	defer l.mu.Unlock()
	merged := make(map[string]interface{}, len(l.fields)+len(fields))
	for k, v := range l.fields {
		merged[k] = v
	}
	for k, v := range fields {
		merged[k] = v
	}
	return &Logger{out: l.out, level: l.level, fields: merged}
}

func (l *Logger) log(level Level, msg string, extra map[string]interface{}) {
	if !l.shouldLog(level) {
		return
	}
	entry := map[string]interface{}{
		"ts":      time.Now().UTC().Format(time.RFC3339Nano),
		"level":   string(level),
		"message": msg,
	}
	for k, v := range l.fields {
		entry[k] = v
	}
	for k, v := range extra {
		entry[k] = v
	}
	data, _ := json.Marshal(entry)
	l.mu.Lock()
	fmt.Fprintln(l.out, string(data))
	l.mu.Unlock()
}

func (l *Logger) shouldLog(level Level) bool {
	order := map[Level]int{DebugLevel: 0, InfoLevel: 1, WarnLevel: 2, ErrorLevel: 3}
	return order[level] >= order[l.level]
}

func (l *Logger) Debug(msg string, extra ...map[string]interface{}) { l.log(DebugLevel, msg, merge(extra)) }
func (l *Logger) Info(msg string, extra ...map[string]interface{})  { l.log(InfoLevel, msg, merge(extra)) }
func (l *Logger) Warn(msg string, extra ...map[string]interface{})  { l.log(WarnLevel, msg, merge(extra)) }
func (l *Logger) Error(msg string, extra ...map[string]interface{}) { l.log(ErrorLevel, msg, merge(extra)) }

func merge(maps []map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{})
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}
