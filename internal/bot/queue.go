package bot

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"raah-daro/internal/logs"
)

// QueuedAlert represents one outbound Telegram notification persisted on disk until acknowledged.
type QueuedAlert struct {
	ID        string    `json:"id"`
	Key       string    `json:"key"`
	Severity  string    `json:"severity"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
	Attempts  int       `json:"attempts"`
	LastError string    `json:"last_error,omitempty"`
}

// AlertQueue is a bounded, crash-safe (atomic 0600 JSON) alert buffer for Telegram outages.
type AlertQueue struct {
	mu       sync.Mutex
	path     string
	maxItems int
	items    []QueuedAlert
	seq      atomic.Uint64
}

// LoadAlertQueue opens or initializes a bounded on-disk alert queue at path.
func LoadAlertQueue(path string, maxItems int) (*AlertQueue, error) {
	if maxItems <= 0 {
		maxItems = 200
	}
	q := &AlertQueue{
		path:     path,
		maxItems: maxItems,
	}
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			if !os.IsNotExist(err) {
				return nil, fmt.Errorf("failed to read alert queue %s: %w", path, err)
			}
		} else if len(raw) > 0 {
			var parsed []QueuedAlert
			if jerr := json.Unmarshal(raw, &parsed); jerr != nil {
				return nil, fmt.Errorf("failed to parse alert queue %s: %w", path, jerr)
			}
			q.items = parsed
			q.trimToCapLocked()
		}
	}
	return q, nil
}

func (q *AlertQueue) trimToCapLocked() {
	for len(q.items) > q.maxItems {
		evictIdx := -1
		for i, item := range q.items {
			if item.Severity != "critical" {
				evictIdx = i
				break
			}
		}
		if evictIdx < 0 {
			evictIdx = 0
		}
		q.items = append(q.items[:evictIdx], q.items[evictIdx+1:]...)
	}
}

func (q *AlertQueue) persistLocked() error {
	if q.path == "" {
		return nil
	}
	dir := filepath.Dir(q.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("failed to create queue dir %s: %w", dir, err)
	}
	_ = os.Chmod(dir, 0700)

	data, err := json.MarshalIndent(q.items, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp := q.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return fmt.Errorf("failed to write alert queue tmp file: %w", err)
	}
	_ = os.Chmod(tmp, 0600)
	if err := os.Rename(tmp, q.path); err != nil {
		return fmt.Errorf("failed to commit alert queue %s: %w", q.path, err)
	}
	_ = os.Chmod(q.path, 0600)
	return nil
}

// Enqueue appends alert cleanly, deduplicating pending same-key non-critical items and enforcing QueueMaxItems.
func (q *AlertQueue) Enqueue(alert QueuedAlert) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	if alert.CreatedAt.IsZero() {
		alert.CreatedAt = time.Now().UTC()
	}
	if alert.ID == "" {
		seq := q.seq.Add(1)
		alert.ID = fmt.Sprintf("al-%d-%d", alert.CreatedAt.UnixNano(), seq)
	}
	alert.Text = logs.Redact(alert.Text)
	alert.LastError = logs.Redact(alert.LastError)

	// Coalesce pending identical-key alerts while keeping first-seen outages fresh without flooding.
	if alert.Key != "" {
		for i := len(q.items) - 1; i >= 0; i-- {
			if q.items[i].Key == alert.Key && (q.items[i].Text == alert.Text || alert.Severity != "critical") {
				q.items[i].Text = alert.Text
				q.items[i].Severity = alert.Severity
				return q.persistLocked()
			}
		}
	}

	if len(q.items) >= q.maxItems {
		evictIdx := -1
		for i, item := range q.items {
			if item.Severity != "critical" {
				evictIdx = i
				break
			}
		}
		if evictIdx < 0 {
			evictIdx = 0
		}
		q.items = append(q.items[:evictIdx], q.items[evictIdx+1:]...)
	}

	q.items = append(q.items, alert)
	return q.persistLocked()
}

// Peek returns the oldest pending alert without removing it from the queue.
func (q *AlertQueue) Peek() (QueuedAlert, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return QueuedAlert{}, false
	}
	return q.items[0], true
}

// Ack removes the delivered alert by ID and persists the remaining queue cleanly.
func (q *AlertQueue) Ack(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, item := range q.items {
		if item.ID == id {
			q.items = append(q.items[:i], q.items[i+1:]...)
			return q.persistLocked()
		}
	}
	return nil
}

// MarkFailed increments Attempts and stores a redacted delivery failure reason on the alert.
func (q *AlertQueue) MarkFailed(id, errMsg string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.items {
		if q.items[i].ID == id {
			q.items[i].Attempts++
			q.items[i].LastError = logs.Redact(errMsg)
			return q.persistLocked()
		}
	}
	return nil
}

// Len returns the number of alerts currently pending delivery.
func (q *AlertQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

// Items returns a snapshot copy of currently queued alerts.
func (q *AlertQueue) Items() []QueuedAlert {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]QueuedAlert, len(q.items))
	copy(out, q.items)
	return out
}
