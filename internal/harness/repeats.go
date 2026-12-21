package harness

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// Both limits are guesses to measure.
const (
	repeatedFailures  = 3
	repeatedSuccesses = 10
)

// The web app's transcript and step log read this line (repeatLine in
// step-log.ts).
func RepeatLine(repeat runnerv1.ToolRepeat) string {
	kind := "result"
	if repeat.Failed {
		kind = "failure"
	}
	return fmt.Sprintf("  same %s %d times: %s", kind, repeat.Count, repeat.Name)
}

// Only digests are kept, since a tool's input and output can hold secrets.
type digest [sha256.Size]byte

func callDigest(name string, input any) digest {
	h := sha256.New()
	writePart(h, name)
	writePart(h, input)
	return digest(h.Sum(nil))
}

func resultDigest(failed bool, result any) digest {
	h := sha256.New()
	writePart(h, failed)
	writePart(h, result)
	return digest(h.Sum(nil))
}

// The length goes first, so two parts never run into each other.
func writePart(h hash.Hash, value any) {
	data := canonical(value)
	_, _ = fmt.Fprintf(h, "%d:", len(data))
	_, _ = h.Write(data)
}

func canonical(value any) []byte {
	if raw, ok := value.(json.RawMessage); ok {
		var decoded any
		if json.Unmarshal(raw, &decoded) != nil {
			return raw
		}
		value = decoded
	}
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Appendf(nil, "%#v", value)
	}
	return data
}

type streak struct {
	result digest
	count  int
	found  int
}

// Other calls in between do not break a streak, so a loop of several calls is
// found too.
type repeats struct {
	streaks map[digest]*streak
	found   []runnerv1.ToolRepeat
}

func newRepeats() repeats {
	return repeats{streaks: map[digest]*streak{}}
}

func (r *repeats) observe(name string, call digest, failed bool, result any) string {
	got := resultDigest(failed, result)
	s := r.streaks[call]
	if s == nil || s.result != got {
		s = &streak{result: got, found: -1}
		r.streaks[call] = s
	}
	s.count++
	threshold := repeatedSuccesses
	if failed {
		threshold = repeatedFailures
	}
	if s.count < threshold {
		return ""
	}
	repeat := runnerv1.ToolRepeat{Name: name, Count: s.count, Failed: failed}
	switch {
	case s.found >= 0:
		r.found[s.found].Count = s.count
	case len(r.found) < runnerv1.MaxToolRepeats:
		s.found = len(r.found)
		r.found = append(r.found, repeat)
	}
	return RepeatLine(repeat)
}
