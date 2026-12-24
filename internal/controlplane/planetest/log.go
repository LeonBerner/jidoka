package planetest

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync"
)

// Log holds what the control plane logged, with the audit log.
type Log struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *Log) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// Forget drops what the control plane logged until now.
func (l *Log) Forget() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.text.Reset()
}

type AuditRecord struct {
	Audit     bool   `json:"audit"`
	Action    string `json:"action"`
	ActorID   string `json:"actor_id"`
	ActorName string `json:"actor_name"`
	Target    string `json:"target"`
	Outcome   string `json:"outcome"`
	Attempted string `json:"attempted"`
	Repo      string `json:"repository"`
	Reason    string `json:"reason"`
	IP        string `json:"ip"`
	Peer      string `json:"peer"`
}

// Audit lists the audit log's records of one action, oldest first.
func (l *Log) Audit(action string) []AuditRecord {
	var records []AuditRecord
	for line := range strings.Lines(l.String()) {
		var record AuditRecord
		if json.Unmarshal([]byte(line), &record) == nil && record.Audit && record.Action == action {
			records = append(records, record)
		}
	}
	return records
}
