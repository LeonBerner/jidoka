package planetest

import (
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// RunnerStream is the open connection of a runner.
type RunnerStream struct {
	t        testing.TB
	stream   *connect.BidiStreamForClient[runnerv1.RunnerMessage, runnerv1.ControlMessage]
	received chan runnerv1.ControlMessage
	ended    chan error
}

var h2c = func() *http.Client {
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	return &http.Client{Transport: &http.Transport{Protocols: &protocols}}
}()

// Connect opens a stream and sends these messages, of which the first is a
// hello for a runner that follows the protocol.
func (r *Runner) Connect(t testing.TB, messages ...runnerv1.RunnerMessage) *RunnerStream {
	t.Helper()
	client := connect.NewClient[runnerv1.RunnerMessage, runnerv1.ControlMessage](h2c, r.url+"/api"+runnerv1.ConnectProcedure, connect.WithCodec(runnerv1.Codec{}))
	s := &RunnerStream{t: t, stream: client.CallBidiStream(t.Context()), received: make(chan runnerv1.ControlMessage, 256), ended: make(chan error, 1)}
	s.stream.RequestHeader().Set("Authorization", "Bearer "+r.Token)
	t.Cleanup(s.Close)
	go func() {
		for {
			message, err := s.stream.Receive()
			if err != nil {
				s.ended <- err
				return
			}
			s.received <- *message
		}
	}()
	for _, message := range messages {
		s.Send(message)
	}
	return s
}

// Welcomed opens a stream with the runner's hello and waits for the welcome.
func (r *Runner) Welcomed(t testing.TB) *RunnerStream {
	t.Helper()
	stream := r.Connect(t, runnerv1.RunnerMessage{Hello: &r.Hello})
	if message := stream.Receive(patience); message.Welcome == nil {
		t.Fatalf("first message = %+v, want a welcome", message)
	}
	return stream
}

// Close ends both sides, because a cancelled context does not end a stream
// whose request is still open.
func (s *RunnerStream) Close() {
	_ = s.stream.CloseRequest()
	_ = s.stream.CloseResponse()
}

// Send reports no error, because End says why a stream ended.
func (s *RunnerStream) Send(message runnerv1.RunnerMessage) { _ = s.stream.Send(&message) }

func (s *RunnerStream) Ready() { s.Send(runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}}) }

func (s *RunnerStream) Receive(within time.Duration) runnerv1.ControlMessage {
	s.t.Helper()
	select {
	case message := <-s.received:
		return message
	case err := <-s.ended:
		s.t.Fatalf("the stream ended: %v", err)
	case <-time.After(within):
		s.t.Fatalf("no message in %s", within)
	}
	return runnerv1.ControlMessage{}
}

// Quiet fails if a message comes in this time.
func (s *RunnerStream) Quiet(during time.Duration) {
	s.t.Helper()
	select {
	case message := <-s.received:
		s.t.Fatalf("unexpected message %+v", message)
	case err := <-s.ended:
		s.t.Fatalf("the stream ended: %v", err)
	case <-time.After(during):
	}
}

// End waits until the control plane ends the stream, and says why it did.
func (s *RunnerStream) End() error {
	s.t.Helper()
	select {
	case err := <-s.ended:
		return err
	case <-time.After(patience):
		s.t.Fatalf("the stream did not end in %s", patience)
		return nil
	}
}
