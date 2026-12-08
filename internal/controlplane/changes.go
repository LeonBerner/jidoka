package controlplane

import (
	"context"
	"fmt"
	"strings"

	"github.com/LeonBerner/jidoka/internal/database"
)

// announce tells the processes of the control plane what a store committed.
// This process hears it at once. On PostgreSQL it also goes out on the changes
// channel, for the processes that share the database.
func (s *Server) announce(c change) {
	s.hear(c)
	if s.changes != nil {
		s.outgoing.add(c)
	}
}

// hear wakes the streams that watch the job, and the outbox, which a change to
// a job may have written to.
func (s *Server) hear(c change) {
	s.feed.publish(c)
	if !c.output {
		s.engine.Wake()
	}
}

// shareChanges sends this process's changes on the changes channel and hears
// those of the other processes, until ctx ends. It returns once it listens, so
// no change that commits after it returns is missed. It is a no-op on SQLite,
// where one process runs the control plane.
func (s *Server) shareChanges(ctx context.Context) (stopped func(), err error) {
	if s.changes == nil {
		return func() {}, nil
	}
	listening, err := s.changes.Listen(ctx, func(payload string) {
		from, changes, ok := decodeChanges(payload)
		if !ok {
			fmt.Fprintf(s.log, "jidoka: ignored a change that does not parse: %q\n", payload)
			return
		}
		if from == s.process {
			return
		}
		for _, c := range changes {
			s.hear(c)
		}
	}, func(err error) {
		fmt.Fprintf(s.log, "jidoka: lost the changes channel, listening again: %v\n", err)
	})
	if err != nil {
		return nil, fmt.Errorf("listen for the changes of other processes: %w", err)
	}
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.outgoing.wake:
			}
			for _, payload := range encodeChanges(s.process, s.outgoing.take()) {
				if err := s.changes.Send(ctx, payload); err != nil && ctx.Err() == nil {
					fmt.Fprintf(s.log, "jidoka: send a change to the other processes: %v\n", err)
				}
			}
		}
	}()
	return func() { <-listening; <-sent }, nil
}

// encodeChanges writes changes as payloads of the changes channel: the sending
// process on the first line, then one change a line as job, run and "output"
// or "", split by tabs. A payload fits in a notification, so a long batch takes
// several.
func encodeChanges(from string, changes []change) []string {
	var payloads []string
	var b strings.Builder
	for _, c := range changes {
		output := ""
		if c.output {
			output = "output"
		}
		line := "\n" + c.job + "\t" + c.run + "\t" + output
		if b.Len() > 0 && b.Len()+len(line) > database.MaxPayload {
			payloads = append(payloads, b.String())
			b.Reset()
		}
		if b.Len() == 0 {
			b.WriteString(from)
		}
		b.WriteString(line)
	}
	if b.Len() > 0 {
		payloads = append(payloads, b.String())
	}
	return payloads
}

func decodeChanges(payload string) (from string, changes []change, ok bool) {
	from, rest, ok := strings.Cut(payload, "\n")
	if !ok {
		return "", nil, false
	}
	for line := range strings.SplitSeq(rest, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 || fields[0] == "" || (fields[2] != "" && fields[2] != "output") {
			return "", nil, false
		}
		changes = append(changes, change{job: fields[0], run: fields[1], output: fields[2] == "output"})
	}
	return from, changes, true
}
