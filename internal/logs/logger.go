package logs

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	DefaultLogFileName  = "raah-daro.log"
	DefaultMaxSizeBytes = 5 * 1024 * 1024 // 5 MiB per file
	DefaultMaxBackups   = 3               // up to 3 rotated files (.1, .2, .3)
	DefaultDedupeWindow = 5 * time.Second
)

// LogEntry represents one structured, secret-redacted local log record.
type LogEntry struct {
	Timestamp   time.Time `json:"ts"`
	Level       string    `json:"level"`
	Component   string    `json:"component"`
	Message     string    `json:"msg"`
	RepeatCount int       `json:"repeat_count,omitempty"`
}

// Config configures local rotating log storage, redaction, and deduplication.
type Config struct {
	Dir          string
	FileName     string
	MaxSizeBytes int64
	MaxBackups   int
	DedupeWindow time.Duration
	MirrorWriter io.Writer
}

func (c Config) withDefaults() Config {
	if c.FileName == "" {
		c.FileName = DefaultLogFileName
	}
	if c.MaxSizeBytes <= 0 {
		c.MaxSizeBytes = DefaultMaxSizeBytes
	}
	if c.MaxBackups <= 0 {
		c.MaxBackups = DefaultMaxBackups
	}
	if c.DedupeWindow < 0 {
		c.DedupeWindow = 0
	}
	return c
}

// Logger writes redacted, size-rotated, duplicate-coalesced logs to disk and optional mirror writer.
type Logger struct {
	cfg     Config
	logPath string

	mu          sync.Mutex
	file        *os.File
	currentSize int64
	closed      bool

	lastKey     string
	lastLevel   string
	lastComp    string
	lastMsg     string
	lastAt      time.Time
	repeatCount int
}

// NewLogger initializes the log directory (0700) and opens the primary log file (0600).
func NewLogger(cfg Config) (*Logger, error) {
	if cfg.Dir == "" {
		return nil, errors.New("log directory cannot be empty")
	}
	cfg = cfg.withDefaults()

	if err := os.MkdirAll(cfg.Dir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create log directory %s: %w", cfg.Dir, err)
	}
	_ = os.Chmod(cfg.Dir, 0700)

	logPath := filepath.Join(cfg.Dir, cfg.FileName)
	l := &Logger{
		cfg:     cfg,
		logPath: logPath,
	}

	if err := l.openCurrentFile(); err != nil {
		return nil, err
	}
	return l, nil
}

// LogFilePath returns the primary log file path for a node data directory.
func LogFilePath(dataDir string) string {
	return filepath.Join(dataDir, "logs", DefaultLogFileName)
}

func (l *Logger) openCurrentFile() error {
	f, err := os.OpenFile(l.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("failed to open log file %s: %w", l.logPath, err)
	}
	_ = os.Chmod(l.logPath, 0600)

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}

	l.file = f
	l.currentSize = info.Size()
	return nil
}

// Log records a log event, redacting sensitive content and suppressing rapid identical repeats.
func (l *Logger) Log(level, component, format string, args ...any) {
	rawMsg := format
	if len(args) > 0 {
		rawMsg = fmt.Sprintf(format, args...)
	}
	safeMsg := Redact(strings.TrimRight(rawMsg, "\r\n"))
	level = strings.ToUpper(strings.TrimSpace(level))
	if level == "" {
		level = "INFO"
	}
	if component == "" {
		component = "core"
	}

	now := time.Now().UTC()
	dedupeKey := level + "|" + component + "|" + safeMsg

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.closed {
		return
	}

	if l.cfg.DedupeWindow > 0 && l.lastKey == dedupeKey && now.Sub(l.lastAt) <= l.cfg.DedupeWindow {
		l.repeatCount++
		l.lastAt = now
		return
	}

	// Flush pending duplicate summary before emitting the new message
	l.flushDuplicatesLocked(now)

	entry := LogEntry{
		Timestamp: now,
		Level:     level,
		Component: component,
		Message:   safeMsg,
	}
	l.emitEntryLocked(entry)

	l.lastKey = dedupeKey
	l.lastLevel = level
	l.lastComp = component
	l.lastMsg = safeMsg
	l.lastAt = now
	l.repeatCount = 0
}

// Infof logs an INFO-level message.
func (l *Logger) Infof(component, format string, args ...any) {
	l.Log("INFO", component, format, args...)
}

// Warnf logs a WARN-level message.
func (l *Logger) Warnf(component, format string, args ...any) {
	l.Log("WARN", component, format, args...)
}

// Errorf logs an ERROR-level message.
func (l *Logger) Errorf(component, format string, args ...any) {
	l.Log("ERROR", component, format, args...)
}

func (l *Logger) flushDuplicatesLocked(now time.Time) {
	if l.repeatCount <= 0 {
		return
	}
	summary := LogEntry{
		Timestamp:   now,
		Level:       l.lastLevel,
		Component:   l.lastComp,
		Message:     fmt.Sprintf("(repeated %d times) %s", l.repeatCount, l.lastMsg),
		RepeatCount: l.repeatCount,
	}
	l.emitEntryLocked(summary)
	l.repeatCount = 0
}

func (l *Logger) emitEntryLocked(entry LogEntry) {
	if l.cfg.MirrorWriter != nil {
		localTS := entry.Timestamp.Local().Format("15:04:05")
		_, _ = fmt.Fprintf(l.cfg.MirrorWriter, "[%s] [%s] %s\n", localTS, entry.Level, entry.Message)
	}

	if l.file == nil {
		return
	}

	line, err := json.Marshal(entry)
	if err != nil {
		return
	}
	line = append(line, '\n')

	if l.currentSize+int64(len(line)) > l.cfg.MaxSizeBytes && l.currentSize > 0 {
		_ = l.rotateLocked()
	}

	if l.file != nil {
		n, err := l.file.Write(line)
		if err == nil {
			l.currentSize += int64(n)
		}
	}
}

func (l *Logger) rotateLocked() error {
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}

	// Shift backups: .N-1 -> .N
	for i := l.cfg.MaxBackups; i >= 2; i-- {
		src := fmt.Sprintf("%s.%d", l.logPath, i-1)
		dst := fmt.Sprintf("%s.%d", l.logPath, i)
		if _, err := os.Stat(src); err == nil {
			_ = os.Remove(dst)
			_ = os.Rename(src, dst)
		}
	}

	if l.cfg.MaxBackups >= 1 {
		firstBackup := l.logPath + ".1"
		_ = os.Remove(firstBackup)
		_ = os.Rename(l.logPath, firstBackup)
		_ = os.Chmod(firstBackup, 0600)
	} else {
		_ = os.Remove(l.logPath)
	}

	return l.openCurrentFile()
}

// Close flushes any suppressed repeat count and closes the log file cleanly.
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.closed {
		return nil
	}
	l.flushDuplicatesLocked(time.Now().UTC())
	l.closed = true
	if l.file != nil {
		err := l.file.Close()
		l.file = nil
		return err
	}
	return nil
}

// ReadTail reads up to limit most recent structured entries from logPath (and .1 backup if needed).
func ReadTail(logPath string, limit int) ([]LogEntry, error) {
	if limit <= 0 {
		limit = 50
	}

	var entries []LogEntry

	// Load from .1 backup first if active file has fewer than limit entries
	readOne := func(path string) ([]LogEntry, error) {
		f, err := os.Open(path)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, nil
			}
			return nil, err
		}
		defer f.Close()

		var parsed []LogEntry
		scanner := bufio.NewScanner(f)
		// Guard against oversized malformed lines while keeping generous limit for log entries
		scanner.Buffer(make([]byte, 4096), 256*1024)
		for scanner.Scan() {
			text := strings.TrimSpace(scanner.Text())
			if text == "" {
				continue
			}
			var e LogEntry
			if err := json.Unmarshal([]byte(text), &e); err != nil {
				continue
			}
			parsed = append(parsed, e)
		}
		if err := scanner.Err(); err != nil {
			return nil, err
		}
		return parsed, nil
	}

	currentEntries, err := readOne(logPath)
	if err != nil {
		return nil, err
	}

	if len(currentEntries) < limit {
		prevEntries, _ := readOne(logPath + ".1")
		if len(prevEntries) > 0 {
			entries = append(prevEntries, currentEntries...)
		} else {
			entries = currentEntries
		}
	} else {
		entries = currentEntries
	}

	if len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}
	if entries == nil {
		entries = []LogEntry{}
	}
	return entries, nil
}
