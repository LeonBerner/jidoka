package controlplane

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type lineStream struct{ io.Writer }

var h2c = func() *http.Client {
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	return &http.Client{Transport: &http.Transport{Protocols: &protocols}}
}()

func (s lineStream) Send(line *string) error {
	if _, err := io.WriteString(s.Writer, *line+"\n"); err != nil {
		return err
	}
	return http.NewResponseController(s.Writer.(http.ResponseWriter)).Flush()
}

func TestAQuietStreamOutlivesTheServersTimeoutsAndItsLastMessage(t *testing.T) {
	const timeout = 300 * time.Millisecond
	web := httptest.NewUnstartedServer(outliveTimeouts(timeout, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if send(r.Context(), lineStream{w}, new("early")) == nil {
			time.Sleep(3 * timeout)
			_ = send(r.Context(), lineStream{w}, new("late"))
		}
	})))
	web.Config.Protocols = serverProtocols()
	web.Config.ReadTimeout, web.Config.WriteTimeout = timeout, timeout
	web.Start()
	defer web.Close()

	for name, client := range map[string]*http.Client{"HTTP/1.1": web.Client(), "HTTP/2": h2c} {
		t.Run(name, func(t *testing.T) {
			response, err := client.Get(web.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			lines := bufio.NewScanner(response.Body)
			for _, want := range []string{"early", "late"} {
				if !lines.Scan() || lines.Text() != want {
					t.Fatalf("the stream sent %q and then %v, want %q", lines.Text(), lines.Err(), want)
				}
			}
		})
	}
}
