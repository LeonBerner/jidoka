package planetest

import (
	"bytes"
	"encoding/json"
	"slices"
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

// AuditRecords lists the audit log, oldest first.
func (l *Log) AuditRecords() []AuditRecord {
	var records []AuditRecord
	for line := range strings.Lines(l.String()) {
		var record AuditRecord
		if json.Unmarshal([]byte(line), &record) == nil && record.Audit {
			records = append(records, record)
		}
	}
	return records
}

// Audit lists the records of one action.
func (l *Log) Audit(action string) []AuditRecord {
	return slices.DeleteFunc(l.AuditRecords(), func(record AuditRecord) bool { return record.Action != action })
}
