package runner

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
)

// The runner reads /proc itself and starts no ps, so no signal can stop the scan.
func processTable() ([]processEntry, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("read /proc: %w", err)
	}
	var table []processEntry
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		// A process that ended after the listing has no stat file.
		stat, err := os.ReadFile("/proc/" + entry.Name() + "/stat")
		if err != nil {
			continue
		}
		if parent, group, ok := parseProcStat(stat); ok {
			table = append(table, processEntry{pid, parent, group})
		}
	}
	return table, nil
}

// The command name can hold spaces and parentheses, so the fields start after
// the last ")".
func parseProcStat(stat []byte) (parent, group int, ok bool) {
	end := bytes.LastIndexByte(stat, ')')
	if end < 0 {
		return 0, 0, false
	}
	fields := bytes.Fields(stat[end+1:])
	if len(fields) < 3 {
		return 0, 0, false
	}
	parent, e1 := strconv.Atoi(string(fields[1]))
	group, e2 := strconv.Atoi(string(fields[2]))
	if e1 != nil || e2 != nil {
		return 0, 0, false
	}
	return parent, group, true
}
