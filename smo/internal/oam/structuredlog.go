// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// JSONLogger emits one JSON object per line. Drop-in for the
// `Logger` interface used by every smo subsystem.
type JSONLogger struct {
	out io.Writer
	mu  sync.Mutex
}

// NewJSONLogger emits JSON to `w` (stderr if nil).
func NewJSONLogger(w io.Writer) *JSONLogger {
	if w == nil {
		w = os.Stderr
	}
	return &JSONLogger{out: w}
}

func (l *JSONLogger) emit(level, format string, args ...any) {
	entry := map[string]any{
		"ts":    time.Now().UTC().Format(time.RFC3339Nano),
		"level": level,
		"msg":   fmt.Sprintf(format, args...),
	}
	b, err := json.Marshal(entry)
	if err != nil {
		return
	}
	b = append(b, '\n')
	l.mu.Lock()
	_, _ = l.out.Write(b)
	l.mu.Unlock()
}

// Infof logs at INFO level.
func (l *JSONLogger) Infof(format string, args ...any) { l.emit("INFO", format, args...) }

// Warnf logs at WARN level.
func (l *JSONLogger) Warnf(format string, args ...any) { l.emit("WARN", format, args...) }

// Errorf logs at ERROR level.
func (l *JSONLogger) Errorf(format string, args ...any) { l.emit("ERROR", format, args...) }
