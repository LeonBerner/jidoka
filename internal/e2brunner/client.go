package e2brunner

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// envdPort is where envd listens in every sandbox.
	envdPort = "49983"
	// sandboxUser runs the process and owns the files Jidoka writes.
	sandboxUser = "user"
	// keepaliveSeconds asks envd for a keepalive event this often on a
	// process stream, and streamIdleLimit gives up on a stream that sends
	// nothing for three times as long.
	keepaliveSeconds = 50
	streamIdleLimit  = 3 * keepaliveSeconds * time.Second
	// callTimeout bounds each call to E2B that is not a process stream.
	callTimeout    = time.Minute
	maxErrorBody   = 4 << 10
	maxEnvelope    = 16 << 20
	flagCompressed = 0x01
	flagEndStream  = 0x02
)

// Neither client follows a redirect, so the API key and a sandbox's access
// token reach only the host they were meant for. A process stream lasts as
// long as its run, so only other calls have a timeout.
var (
	noRedirect   = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	httpClient   = &http.Client{Timeout: callTimeout, CheckRedirect: noRedirect}
	streamClient = &http.Client{CheckRedirect: noRedirect}
)

// statusError is an answer from E2B other than the one a call expects.
type statusError struct {
	status  int
	message string
}

func (e *statusError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.status, e.message) }

func readStatusError(response *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBody))
	message := strings.TrimSpace(string(body))
	var answer struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &answer) == nil && answer.Message != "" {
		message = answer.Message
	}
	return &statusError{status: response.StatusCode, message: message}
}

// api is E2B's control API, which only the runner's API key opens.
type api struct {
	url string
	key string
}

// sandbox is one E2B sandbox and the token that opens its envd.
type sandbox struct {
	ID          string `json:"sandboxID"`
	AccessToken string `json:"envdAccessToken"`
}

// newSandbox is what POST /v2/sandboxes takes. TemplateID is a template's or a
// snapshot's. Timeout is in seconds.
type newSandbox struct {
	TemplateID string            `json:"templateID"`
	Timeout    int               `json:"timeout"`
	Metadata   map[string]string `json:"metadata"`
	Network    *network          `json:"network,omitempty"`
}

// network limits where a sandbox may connect. An allowed destination wins over
// a denied one.
type network struct {
	AllowOut []string `json:"allowOut,omitempty"`
	DenyOut  []string `json:"denyOut,omitempty"`
}

func (a api) request(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, a.url+path, reader)
	if err != nil {
		return nil, err
	}
	request.Header.Set("X-API-Key", a.key)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	return request, nil
}

func (a api) call(ctx context.Context, method, path string, body any) (*http.Response, error) {
	request, err := a.request(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	return httpClient.Do(request)
}

func (a api) create(ctx context.Context, body newSandbox) (sandbox, error) {
	response, err := a.call(ctx, http.MethodPost, "/v2/sandboxes", body)
	if err != nil {
		return sandbox{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		return sandbox{}, readStatusError(response)
	}
	var created sandbox
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&created); err != nil {
		return sandbox{}, fmt.Errorf("decode the new sandbox: %w", err)
	}
	if created.ID == "" || created.AccessToken == "" {
		return sandbox{}, errors.New("the new sandbox has no ID or envd access token")
	}
	return created, nil
}

// kill kills the sandbox. One E2B no longer knows counts as killed.
func (a api) kill(ctx context.Context, id string) error {
	return a.remove(ctx, "/sandboxes/"+url.PathEscape(id))
}

// remove deletes what path names. What E2B no longer knows counts as deleted.
func (a api) remove(ctx context.Context, path string) error {
	response, err := a.call(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNoContent || response.StatusCode == http.StatusNotFound {
		return nil
	}
	return readStatusError(response)
}

// list returns the IDs of the running and paused sandboxes whose metadata holds
// every pair in metadata, from every page.
func (a api) list(ctx context.Context, metadata map[string]string) ([]string, error) {
	filter := url.Values{}
	for key, value := range metadata {
		filter.Set(key, value)
	}
	listed, err := pages[sandbox](ctx, a, "/v2/sandboxes", url.Values{"metadata": {filter.Encode()}, "state": {"running,paused"}})
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(listed))
	for _, box := range listed {
		ids = append(ids, box.ID)
	}
	return ids, nil
}

// snapshot is the disk of a sandbox, which a new sandbox can start from. Its ID
// takes the place of a template's.
type snapshot struct {
	ID string `json:"snapshotID"`
	// Names are the full names, such as team/name:default.
	Names []string `json:"names"`
}

// snapshot takes a snapshot of the running sandbox's disk, without its
// memory, and returns the snapshot's ID. A sandbox created from it boots
// afresh. It drops the sandbox's open connections.
func (a api) snapshot(ctx context.Context, id, name string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, snapshotTimeout)
	defer cancel()
	request, err := a.request(ctx, http.MethodPost, "/sandboxes/"+url.PathEscape(id)+"/snapshots", map[string]any{"name": name, "memory": false})
	if err != nil {
		return "", err
	}
	// It can take longer than callTimeout.
	response, err := streamClient.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		return "", readStatusError(response)
	}
	var taken snapshot
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&taken); err != nil {
		return "", fmt.Errorf("decode the new snapshot: %w", err)
	}
	if taken.ID == "" {
		return "", errors.New("the new snapshot has no ID")
	}
	return taken.ID, nil
}

// deleteSnapshot deletes the snapshot, as E2B's own SDK does: as a template.
// One E2B no longer knows counts as deleted.
func (a api) deleteSnapshot(ctx context.Context, id string) error {
	return a.remove(ctx, "/templates/"+url.PathEscape(id))
}

// snapshots returns every snapshot of the key's team, from every page.
func (a api) snapshots(ctx context.Context) ([]snapshot, error) {
	return pages[snapshot](ctx, a, "/snapshots", url.Values{})
}

// pages returns the items of every page of the list at path.
func pages[T any](ctx context.Context, a api, path string, query url.Values) ([]T, error) {
	query.Set("limit", "100")
	var items []T
	for {
		page, next, err := onePage[T](ctx, a, path+"?"+query.Encode())
		if err != nil {
			return nil, err
		}
		items = append(items, page...)
		if next == "" {
			return items, nil
		}
		query.Set("nextToken", next)
	}
}

func onePage[T any](ctx context.Context, a api, path string) ([]T, string, error) {
	response, err := a.call(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, "", readStatusError(response)
	}
	var page []T
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&page); err != nil {
		return nil, "", fmt.Errorf("decode the list at %s: %w", response.Request.URL.Path, err)
	}
	return page, response.Header.Get("X-Next-Token"), nil
}

// envd is the agent in one sandbox, reached through E2B's sandbox proxy with
// the sandbox's own access token. It never sees the API key.
type envd struct {
	url     string
	sandbox sandbox
}

func (e envd) request(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, method, e.url+path, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("E2b-Sandbox-Id", e.sandbox.ID)
	request.Header.Set("E2b-Sandbox-Port", envdPort)
	request.Header.Set("X-Access-Token", e.sandbox.AccessToken)
	return request, nil
}

func fileQuery(path string) string {
	return url.Values{"path": {path}, "username": {sandboxUser}}.Encode()
}

// upload writes body to the file at path, an absolute path in the sandbox.
func (e envd) upload(ctx context.Context, path string, body []byte) error {
	request, err := e.request(ctx, http.MethodPost, "/files?"+fileQuery(path), bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/octet-stream")
	response, err := httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return readStatusError(response)
	}
	return nil
}

// download reads the file at path, an absolute path in the sandbox, and
// refuses one longer than limit.
func (e envd) download(ctx context.Context, path string, limit int64) ([]byte, error) {
	request, err := e.request(ctx, http.MethodGet, "/files?"+fileQuery(path), nil)
	if err != nil {
		return nil, err
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, readStatusError(response)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%s is longer than %d bytes", path, limit)
	}
	return body, nil
}

// processConfig is the process a Start request runs.
type processConfig struct {
	Cmd  string            `json:"cmd"`
	Args []string          `json:"args"`
	Envs map[string]string `json:"envs"`
	Cwd  string            `json:"cwd"`
}

type startRequest struct {
	Process processConfig `json:"process"`
	Tag     string        `json:"tag"`
	Stdin   bool          `json:"stdin"`
}

type connectRequest struct {
	Process struct {
		Tag string `json:"tag"`
	} `json:"process"`
}

// start runs process as sandboxUser and streams its events. tag names the
// process for connect.
func (e envd) start(ctx context.Context, process processConfig, tag string) (*processStream, error) {
	return e.stream(ctx, "Start", startRequest{Process: process, Tag: tag})
}

// connect streams the events of the running process named tag from now on.
func (e envd) connect(ctx context.Context, tag string) (*processStream, error) {
	var request connectRequest
	request.Process.Tag = tag
	return e.stream(ctx, "Connect", request)
}

// stream calls a server-streaming procedure of envd's process service with
// the Connect protocol and its JSON codec.
func (e envd) stream(ctx context.Context, procedure string, message any) (*processStream, error) {
	body, err := json.Marshal(message)
	if err != nil {
		return nil, err
	}
	frame := make([]byte, 5, 5+len(body))
	binary.BigEndian.PutUint32(frame[1:], uint32(len(body)))
	streamContext, cancel := context.WithCancel(ctx)
	request, err := e.request(streamContext, http.MethodPost, "/process.Process/"+procedure, bytes.NewReader(append(frame, body...)))
	if err != nil {
		cancel()
		return nil, err
	}
	request.Header.Set("Content-Type", "application/connect+json")
	request.Header.Set("Connect-Protocol-Version", "1")
	request.Header.Set("Keepalive-Ping-Interval", strconv.Itoa(keepaliveSeconds))
	request.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(sandboxUser+":")))
	idle := time.AfterFunc(streamIdleLimit, cancel)
	response, err := streamClient.Do(request)
	if err != nil {
		idle.Stop()
		cancel()
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		defer response.Body.Close()
		idle.Stop()
		cancel()
		return nil, readStatusError(response)
	}
	return &processStream{body: response.Body, idle: idle, cancel: cancel}, nil
}

// processStream is the events of one Start or Connect call, each a Connect
// envelope of JSON. It ends the call when nothing arrives for streamIdleLimit.
type processStream struct {
	body   io.ReadCloser
	idle   *time.Timer
	cancel context.CancelFunc
}

// processEvent is one event of a process. Exactly one field is set, and a
// keepalive sets none.
type processEvent struct {
	Start *struct {
		PID uint32 `json:"pid"`
	} `json:"start"`
	Data *struct {
		Stdout []byte `json:"stdout"`
		Stderr []byte `json:"stderr"`
	} `json:"data"`
	End *processEnd `json:"end"`
}

// processEnd says how a process ended. A zero exit code is left out.
type processEnd struct {
	ExitCode int32  `json:"exitCode"`
	Status   string `json:"status"`
	Error    string `json:"error"`
}

// rpcError is the error a Connect stream ends with.
type rpcError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Code + ": " + e.Message }

// next returns the stream's next event. It returns io.EOF when the stream ends
// cleanly, an *rpcError when it ends with one, and another error when it
// breaks off.
func (s *processStream) next() (processEvent, error) {
	var header [5]byte
	if _, err := io.ReadFull(s.body, header[:]); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return processEvent{}, fmt.Errorf("the process stream broke off: %w", err)
	}
	s.idle.Reset(streamIdleLimit)
	size := binary.BigEndian.Uint32(header[1:])
	if size > maxEnvelope || header[0]&flagCompressed != 0 {
		return processEvent{}, fmt.Errorf("the process stream sent an envelope of %d bytes with flags %#x", size, header[0])
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(s.body, body); err != nil {
		return processEvent{}, fmt.Errorf("the process stream broke off: %w", err)
	}
	if header[0]&flagEndStream != 0 {
		var end struct {
			Error *rpcError `json:"error"`
		}
		if err := json.Unmarshal(body, &end); err != nil {
			return processEvent{}, fmt.Errorf("decode the end of the process stream: %w", err)
		}
		if end.Error != nil {
			return processEvent{}, end.Error
		}
		return processEvent{}, io.EOF
	}
	var message struct {
		Event processEvent `json:"event"`
	}
	if err := json.Unmarshal(body, &message); err != nil {
		return processEvent{}, fmt.Errorf("decode a process event: %w", err)
	}
	return message.Event, nil
}

func (s *processStream) close() {
	s.idle.Stop()
	s.cancel()
	_ = s.body.Close()
}
