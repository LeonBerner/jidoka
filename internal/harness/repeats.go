package harness

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// An agent that calls a tool again and again with the same input, and gets the
// same result each time, is likely in a loop. These are when it is reported:
// a few failures, but more successes, since rereading a file or polling a
// command is often fine. Both are guesses to measure.
const (
	repeatedFailures  = 3
	repeatedSuccesses = 10
)

// RepeatLine is the line under a call that made a repeat, or grew one. Two
// examples are "  same failure 3 times: Bash" and "  same result 10 times:
// Read". The web app's
// transcript and step log read it (repeatLine in step-log.ts).
func RepeatLine(repeat runnerv1.ToolRepeat) string {
	kind := "result"
	if repeat.Failed {
		kind = "failure"
	}
	return fmt.Sprintf("  same %s %d times: %s", kind, repeat.Count, repeat.Name)
}

// digest is a SHA-256 hash of what a call sent or got back. Only digests are
// kept, since a tool's input and output can hold secrets.
type digest [sha256.Size]byte

// callDigest hashes a tool's name with its input. JSON objects hash the same
// whatever the order of their keys.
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

// writePart writes a value's length before it, so two parts never run into
// each other.
func writePart(h hash.Hash, value any) {
	data := canonical(value)
	_, _ = fmt.Fprintf(h, "%d:", len(data))
	_, _ = h.Write(data)
}

// canonical is a value as JSON, with an object's keys in order. Raw JSON is
// decoded first, so its spacing and key order do not count.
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

// streak is how many times in a row a call got the same result. found is its
// place in repeats.found once it is reported, or -1.
type streak struct {
	result digest
	count  int
	found  int
}

// repeats counts, for each call, the results in a row that were the same.
// Other calls in between do not break a streak, so a loop of several calls is
// found too. A different result starts the call's streak again.
type repeats struct {
	streaks map[digest]*streak
	found   []runnerv1.ToolRepeat
}

func newRepeats() repeats {
	return repeats{streaks: map[digest]*streak{}}
}

// observe counts a call that ended and returns the line to write when the call
// made a repeat or grew one, or "".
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
