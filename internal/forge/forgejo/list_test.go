package forgejo

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// A server that ignores page sends the same full page again and again.
func TestListReadsMaxPagesFromAServerThatIgnoresPage(t *testing.T) {
	var reads atomic.Int32
	full := "[" + strings.TrimSuffix(strings.Repeat(`{"id":1},`, pageSize), ",") + "]"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reads.Add(1)
		_, _ = w.Write([]byte(full))
	}))
	t.Cleanup(server.Close)
	found, err := list[label](t.Context(), newClient(server.URL, token), "/labels", nil, 3, nil)
	if !errors.Is(err, errLongList) {
		t.Fatalf("err = %v, want errLongList", err)
	}
	if reads.Load() != 3 || len(found) != 3*pageSize {
		t.Fatalf("read %d pages and %d items, want 3 pages and %d items", reads.Load(), len(found), 3*pageSize)
	}
}
