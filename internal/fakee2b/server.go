// Package fakee2b is a fake E2B for tests: its control API, and the envd of
// each sandbox it makes, whose processes run on this machine.
package fakee2b

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	envdPort    = "49983"
	defaultUser = "user"
)

// StartFunc makes the command a Start request runs. root holds the sandbox's
// files, cmd and args are what the request names, and envs is its
// environment. The server runs the command in the request's cwd below root,
// with only envs and what the command's Env already holds. A nil command fails
// the Start, as envd does for a process it cannot start.
type StartFunc func(root, cmd string, args []string, envs map[string]string) *exec.Cmd

// Sandbox is what the server recorded about one sandbox.
type Sandbox struct {
	ID       string
	Template string
	// Timeout is in seconds.
	Timeout  int
	Metadata map[string]string
	AllowOut []string
	DenyOut  []string
	Killed   bool
}

// Snapshot is what the server recorded about one snapshot.
type Snapshot struct {
	ID   string
	Name string
	// Sandbox is the ID of the sandbox it was taken of.
	Sandbox string
	Deleted bool
}

// Server answers as E2B does for the calls internal/e2brunner makes: APIURL is
// the control API and SandboxURL the proxy in front of each sandbox's envd.
type Server struct {
	APIURL     string
	SandboxURL string
	// Root holds each sandbox's files at Root/<sandbox id>/<absolute path>.
	Root string

	key   string
	start StartFunc

	mu         sync.Mutex
	sandboxes  []*sandbox
	snapshots  []*Snapshot
	pageSize   int
	chunkSize  int
	loseCreate bool
	// refuseSnapshots is the status every snapshot call is refused with.
	refuseSnapshots int
	drop            chan struct{}
	outageEnds      time.Time
}

type sandbox struct {
	Sandbox
	token     string
	processes map[string]*process
	gone      chan struct{}
}

// New starts a fake E2B that takes key as its API key and runs each process
// start makes. It stops when the test ends.
func New(t testing.TB, key string, start StartFunc) *Server {
	s := &Server{Root: t.TempDir(), key: key, start: start, drop: make(chan struct{})}
	control := http.NewServeMux()
	control.HandleFunc("POST /v2/sandboxes", s.create)
	control.HandleFunc("GET /v2/sandboxes", s.list)
	control.HandleFunc("DELETE /sandboxes/{id}", s.kill)
	control.HandleFunc("POST /sandboxes/{id}/snapshots", s.takeSnapshot)
	control.HandleFunc("GET /snapshots", s.listSnapshots)
	control.HandleFunc("DELETE /templates/{id}", s.deleteTemplate)
	envd := http.NewServeMux()
	envd.HandleFunc("POST /files", s.upload)
	envd.HandleFunc("GET /files", s.download)
	envd.HandleFunc("POST /process.Process/Start", s.startProcess)
	envd.HandleFunc("POST /process.Process/Connect", s.connectProcess)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != key {
			fail(w, http.StatusUnauthorized, "Invalid API key")
			return
		}
		control.ServeHTTP(w, r)
	}))
	proxy := httptest.NewServer(envd)
	s.APIURL, s.SandboxURL = api.URL, proxy.URL
	t.Cleanup(func() {
		for _, box := range s.Sandboxes() {
			s.killSandbox(box.ID)
		}
		api.Close()
		proxy.Close()
	})
	return s
}

// Sandboxes returns what the server recorded about each sandbox, oldest first.
func (s *Server) Sandboxes() []Sandbox {
	s.mu.Lock()
	defer s.mu.Unlock()
	var recorded []Sandbox
	for _, box := range s.sandboxes {
		copied := box.Sandbox
		copied.Metadata = maps.Clone(box.Metadata)
		copied.AllowOut, copied.DenyOut = slices.Clone(box.AllowOut), slices.Clone(box.DenyOut)
		recorded = append(recorded, copied)
	}
	return recorded
}

// Snapshots returns what the server recorded about each snapshot, oldest first.
func (s *Server) Snapshots() []Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	var recorded []Snapshot
	for _, each := range s.snapshots {
		recorded = append(recorded, *each)
	}
	return recorded
}

// AddSnapshot makes a snapshot with name, as if another sandbox's was taken.
func (s *Server) AddSnapshot(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.newSnapshot(name, "").ID
}

// DeleteSnapshot deletes the snapshot, as someone else on the team could.
func (s *Server) DeleteSnapshot(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if found := s.findSnapshot(id); found != nil {
		found.Deleted = true
	}
}

// RefuseSnapshots makes every later call to take a snapshot fail with status.
func (s *Server) RefuseSnapshots(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuseSnapshots = status
}

// Add makes a running sandbox with metadata, as if another create made it.
func (s *Server) Add(metadata map[string]string) string {
	box := s.newSandbox(Sandbox{Template: "base", Timeout: 300, Metadata: metadata})
	return box.ID
}

// SetPageSize makes a list page hold at most size items.
func (s *Server) SetPageSize(size int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pageSize = size
}

// SetChunkSize splits a process's output into data events of at most size bytes.
func (s *Server) SetChunkSize(size int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chunkSize = size
}

// LoseNextCreate makes the next create make its sandbox and then break off
// instead of answering.
func (s *Server) LoseNextCreate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loseCreate = true
}

// DropStreams breaks off every open process stream and refuses every call to
// envd for outage, as a network failure would. The processes keep running.
func (s *Server) DropStreams(outage time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.drop)
	s.drop = make(chan struct{})
	s.outageEnds = time.Now().Add(outage)
}

func (s *Server) newSandbox(record Sandbox) *sandbox {
	record.ID = randomHex(10)
	box := &sandbox{Sandbox: record, token: randomHex(16), processes: map[string]*process{}, gone: make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sandboxes = append(s.sandboxes, box)
	return box
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TemplateID string            `json:"templateID"`
		Timeout    int               `json:"timeout"`
		Metadata   map[string]string `json:"metadata"`
		Network    *struct {
			AllowOut []string `json:"allowOut"`
			DenyOut  []string `json:"denyOut"`
		} `json:"network"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || body.TemplateID == "" || body.Timeout < 1 {
		fail(w, http.StatusBadRequest, fmt.Sprintf("invalid sandbox: %v", err))
		return
	}
	record := Sandbox{Template: body.TemplateID, Timeout: body.Timeout, Metadata: body.Metadata}
	if body.Network != nil {
		record.AllowOut, record.DenyOut = body.Network.AllowOut, body.Network.DenyOut
	}
	s.mu.Lock()
	from := s.findSnapshot(record.Template)
	missing := from != nil && from.Deleted
	s.mu.Unlock()
	if missing {
		fail(w, http.StatusNotFound, fmt.Sprintf("template '%s' not found", record.Template))
		return
	}
	box := s.newSandbox(record)
	if from != nil {
		// The new sandbox boots from a copy of the snapshot's disk.
		if err := copyDisk(filepath.Join(s.Root, from.ID), filepath.Join(s.Root, box.ID)); err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.mu.Lock()
	lose := s.loseCreate
	s.loseCreate = false
	s.mu.Unlock()
	if lose {
		panic(http.ErrAbortHandler)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"sandboxID": box.ID, "templateID": box.Template, "clientID": "fake", "envdVersion": "0.5.0", "envdAccessToken": box.token})
}

// takeSnapshot keeps a copy of the sandbox's disk. It refuses a snapshot of
// the memory, which would hold what the sandbox's processes got.
func (s *Server) takeSnapshot(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name   string `json:"name"`
		Memory *bool  `json:"memory"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || body.Name == "" || body.Memory == nil || *body.Memory {
		fail(w, http.StatusBadRequest, fmt.Sprintf("expected a named snapshot without memory: %v", err))
		return
	}
	s.mu.Lock()
	box, refused := s.find(r.PathValue("id")), s.refuseSnapshots
	running := box != nil && !box.Killed
	s.mu.Unlock()
	switch {
	case refused != 0:
		fail(w, refused, "snapshots are not enabled for this team")
		return
	case !running:
		fail(w, http.StatusNotFound, "sandbox not found")
		return
	}
	s.mu.Lock()
	taken := *s.newSnapshot(body.Name, box.ID)
	s.mu.Unlock()
	if err := copyDisk(filepath.Join(s.Root, box.ID), filepath.Join(s.Root, taken.ID)); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(taken.wire())
}

// newSnapshot records a snapshot, whose ID is its full name. s.mu is held.
func (s *Server) newSnapshot(name, sandbox string) *Snapshot {
	taken := &Snapshot{ID: "fake-team/" + name + ":default", Name: name, Sandbox: sandbox}
	s.snapshots = append(s.snapshots, taken)
	return taken
}

// findSnapshot finds the snapshot with id, deleted or not. s.mu is held.
func (s *Server) findSnapshot(id string) *Snapshot {
	for _, each := range s.snapshots {
		if each.ID == id {
			return each
		}
	}
	return nil
}

func (s Snapshot) wire() map[string]any {
	return map[string]any{"snapshotID": s.ID, "names": []string{s.ID}}
}

// copyDisk copies a sandbox's files, which may hold links and directories no
// one can write.
func copyDisk(from, to string) error {
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	if output, err := exec.Command("cp", "-pPR", from+"/.", to).CombinedOutput(); err != nil {
		return fmt.Errorf("copy a sandbox's disk: %w: %s", err, output)
	}
	return nil
}

func (s *Server) listSnapshots(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	var kept []map[string]any
	for _, each := range s.snapshots {
		if !each.Deleted {
			kept = append(kept, each.wire())
		}
	}
	s.mu.Unlock()
	s.page(w, r, kept)
}

// deleteTemplate deletes a snapshot, which E2B keeps as a template.
func (s *Server) deleteTemplate(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	found := s.findSnapshot(r.PathValue("id"))
	known := found != nil && !found.Deleted
	if known {
		found.Deleted = true
	}
	s.mu.Unlock()
	if !known {
		fail(w, http.StatusNotFound, "template not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	filter, err := url.ParseQuery(query.Get("metadata"))
	if err != nil || query.Get("state") != "running,paused" {
		fail(w, http.StatusBadRequest, "invalid list query")
		return
	}
	s.mu.Lock()
	var matching []map[string]any
	for _, box := range s.sandboxes {
		if !box.Killed && matches(box.Metadata, filter) {
			matching = append(matching, map[string]any{"sandboxID": box.ID, "templateID": box.Template, "clientID": "fake", "metadata": box.Metadata, "state": "running", "envdVersion": "0.5.0"})
		}
	}
	s.mu.Unlock()
	s.page(w, r, matching)
}

// page answers with the page of items that r asks for.
func (s *Server) page(w http.ResponseWriter, r *http.Request, items []map[string]any) {
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit < 1 || limit > 100 {
		fail(w, http.StatusBadRequest, "invalid list query")
		return
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("nextToken"))
	s.mu.Lock()
	if s.pageSize > 0 {
		limit = min(limit, s.pageSize)
	}
	s.mu.Unlock()
	end := min(offset+limit, len(items))
	if end < len(items) {
		w.Header().Set("X-Next-Token", strconv.Itoa(end))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(append([]map[string]any{}, items[min(offset, end):end]...))
}

func matches(metadata map[string]string, filter url.Values) bool {
	for key := range filter {
		if metadata[key] != filter.Get(key) {
			return false
		}
	}
	return true
}

func (s *Server) kill(w http.ResponseWriter, r *http.Request) {
	if !s.killSandbox(r.PathValue("id")) {
		fail(w, http.StatusNotFound, "sandbox not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// killSandbox stops every process of the sandbox, as the end of its VM would,
// and reports whether it was running.
func (s *Server) killSandbox(id string) bool {
	s.mu.Lock()
	box := s.find(id)
	if box == nil || box.Killed {
		s.mu.Unlock()
		return false
	}
	box.Killed = true
	close(box.gone)
	processes := slices.Collect(maps.Values(box.processes))
	s.mu.Unlock()
	for _, p := range processes {
		p.stop()
	}
	return true
}

func (s *Server) find(id string) *sandbox {
	for _, box := range s.sandboxes {
		if box.ID == id {
			return box
		}
	}
	return nil
}

// sandboxFor checks a call to envd as E2B's proxy and envd do, and returns
// the sandbox it is for.
func (s *Server) sandboxFor(w http.ResponseWriter, r *http.Request) (*sandbox, bool) {
	if r.Header.Get("X-API-Key") != "" {
		fail(w, http.StatusBadRequest, "the API key never goes to a sandbox")
		return nil, false
	}
	s.mu.Lock()
	box := s.find(r.Header.Get("E2b-Sandbox-Id"))
	running := box != nil && !box.Killed
	outage := time.Now().Before(s.outageEnds)
	s.mu.Unlock()
	switch {
	case outage:
		fail(w, http.StatusBadGateway, "The sandbox is not reachable")
		return nil, false
	case !running || r.Header.Get("E2b-Sandbox-Port") != envdPort:
		fail(w, http.StatusBadGateway, "The sandbox was not found")
		return nil, false
	case r.Header.Get("X-Access-Token") != box.token:
		fail(w, http.StatusUnauthorized, "invalid access token")
		return nil, false
	}
	return box, true
}

// file maps the path a files call names to where it lives below Root.
func (s *Server) file(w http.ResponseWriter, r *http.Request, box *sandbox) (string, bool) {
	query := r.URL.Query()
	if query.Get("username") != defaultUser {
		fail(w, http.StatusUnauthorized, "invalid user")
		return "", false
	}
	name := query.Get("path")
	if !path.IsAbs(name) {
		fail(w, http.StatusBadRequest, "path must be absolute")
		return "", false
	}
	return filepath.Join(s.Root, box.ID, filepath.FromSlash(path.Clean(name))), true
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	box, ok := s.sandboxFor(w, r)
	if !ok {
		return
	}
	name, ok := s.file(w, r, box)
	if !ok {
		return
	}
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		fail(w, http.StatusBadRequest, "expected application/octet-stream")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(name), 0o700)
	}
	if err == nil {
		err = os.WriteFile(name, body, 0o600)
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode([]map[string]string{{"path": r.URL.Query().Get("path"), "name": filepath.Base(name), "type": "file"}})
}

func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	box, ok := s.sandboxFor(w, r)
	if !ok {
		return
	}
	name, ok := s.file(w, r, box)
	if !ok {
		return
	}
	body, err := os.ReadFile(name)
	if err != nil {
		fail(w, http.StatusNotFound, fmt.Sprintf("path '%s' does not exist", r.URL.Query().Get("path")))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(body)
}

// processCall checks a call to the process service and decodes its one
// request envelope into message.
func (s *Server) processCall(w http.ResponseWriter, r *http.Request, message any) (*sandbox, bool) {
	box, ok := s.sandboxFor(w, r)
	if !ok {
		return nil, false
	}
	if r.Header.Get("Content-Type") != "application/connect+json" {
		fail(w, http.StatusUnsupportedMediaType, "expected application/connect+json")
		return nil, false
	}
	if r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte(defaultUser+":")) {
		fail(w, http.StatusUnauthorized, "invalid user")
		return nil, false
	}
	var header [5]byte
	if _, err := io.ReadFull(r.Body, header[:]); err != nil || header[0] != 0 {
		fail(w, http.StatusBadRequest, "expected one uncompressed envelope")
		return nil, false
	}
	body := make([]byte, binary.BigEndian.Uint32(header[1:]))
	decoder := json.NewDecoder(io.LimitReader(r.Body, int64(len(body))))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(message); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	return box, true
}

func (s *Server) startProcess(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Process struct {
			Cmd  string            `json:"cmd"`
			Args []string          `json:"args"`
			Envs map[string]string `json:"envs"`
			Cwd  string            `json:"cwd"`
		} `json:"process"`
		Tag   string `json:"tag"`
		Stdin bool   `json:"stdin"`
	}
	box, ok := s.processCall(w, r, &request)
	if !ok {
		return
	}
	stream := openStream(w)
	root := filepath.Join(s.Root, box.ID)
	var command *exec.Cmd
	if s.start != nil {
		command = s.start(root, request.Process.Cmd, request.Process.Args, request.Process.Envs)
	}
	if command == nil {
		stream.end(&rpcError{Code: "invalid_argument", Message: "the test refused to start " + request.Process.Cmd})
		return
	}
	command.Env = append([]string{}, command.Env...)
	for name, value := range request.Process.Envs {
		command.Env = append(command.Env, name+"="+value)
	}
	command.Dir = filepath.Join(root, filepath.FromSlash(path.Clean("/"+request.Process.Cwd)))
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	s.mu.Lock()
	chunk := s.chunkSize
	s.mu.Unlock()
	p := &process{command: command, subscribers: map[*subscriber]struct{}{}, done: make(chan struct{})}
	command.Stdout, command.Stderr = p.output("stdout", chunk), p.output("stderr", chunk)
	follower := p.subscribe()
	if err := command.Start(); err != nil {
		stream.end(&rpcError{Code: "internal", Message: "error starting process: " + err.Error()})
		return
	}
	s.mu.Lock()
	box.processes[request.Tag] = p
	killed := box.Killed
	s.mu.Unlock()
	if killed {
		p.stop()
	}
	go func() {
		p.finish(command.Wait())
		s.mu.Lock()
		delete(box.processes, request.Tag)
		s.mu.Unlock()
	}()
	s.follow(r, stream, box, p, follower)
}

func (s *Server) connectProcess(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Process struct {
			Tag string `json:"tag"`
		} `json:"process"`
	}
	box, ok := s.processCall(w, r, &request)
	if !ok {
		return
	}
	stream := openStream(w)
	s.mu.Lock()
	p := box.processes[request.Process.Tag]
	s.mu.Unlock()
	if p == nil {
		stream.end(&rpcError{Code: "not_found", Message: fmt.Sprintf("process with tag %s not found", request.Process.Tag)})
		return
	}
	s.follow(r, stream, box, p, p.subscribe())
}

// follow streams the process's events from the moment follower subscribed:
// its start, its output, and its end. It breaks off when DropStreams is
// called or the sandbox is killed.
func (s *Server) follow(r *http.Request, stream *stream, box *sandbox, p *process, follower *subscriber) {
	defer p.unsubscribe(follower)
	s.mu.Lock()
	drop := s.drop
	s.mu.Unlock()
	stream.send(map[string]any{"start": map[string]int{"pid": p.command.Process.Pid}})
	for {
		select {
		case event := <-follower.events:
			stream.send(event)
		case <-p.done:
			for len(follower.events) > 0 {
				stream.send(<-follower.events)
			}
			stream.send(map[string]any{"end": p.end})
			stream.end(nil)
			return
		case <-drop:
			panic(http.ErrAbortHandler)
		case <-box.gone:
			panic(http.ErrAbortHandler)
		case <-r.Context().Done():
			return
		}
	}
}

// process is one process a Start ran, and whoever follows its events.
type process struct {
	command     *exec.Cmd
	mu          sync.Mutex
	subscribers map[*subscriber]struct{}
	done        chan struct{}
	end         map[string]any
}

type subscriber struct {
	events chan map[string]any
	left   chan struct{}
}

func (p *process) subscribe() *subscriber {
	follower := &subscriber{events: make(chan map[string]any, 256), left: make(chan struct{})}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.subscribers[follower] = struct{}{}
	return follower
}

func (p *process) unsubscribe(follower *subscriber) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.subscribers, follower)
	close(follower.left)
}

// output is the process's stdout or stderr, which it hands to every
// subscriber as data events of at most chunk bytes. Output no one follows is
// lost, as with envd.
func (p *process) output(name string, chunk int) io.Writer {
	return writerFunc(func(data []byte) (int, error) {
		for rest := data; len(rest) > 0; {
			size := len(rest)
			if chunk > 0 {
				size = min(size, chunk)
			}
			event := map[string]any{"data": map[string][]byte{name: slices.Clone(rest[:size])}}
			rest = rest[size:]
			p.mu.Lock()
			followers := slices.Collect(maps.Keys(p.subscribers))
			p.mu.Unlock()
			for _, follower := range followers {
				select {
				case follower.events <- event:
				case <-follower.left:
				}
			}
		}
		return len(data), nil
	})
}

func (p *process) finish(err error) {
	end := map[string]any{"exited": true, "status": "exit status 0"}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		end["status"] = exit.String()
		if exit.ExitCode() != 0 {
			end["exitCode"] = exit.ExitCode()
		}
	}
	p.end = end
	close(p.done)
}

// stop ends the process's group as a VM's end would: at once for whatever
// ignores SIGTERM.
func (p *process) stop() {
	group := -p.command.Process.Pid
	_ = syscall.Kill(group, syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		_ = syscall.Kill(group, syscall.SIGKILL)
		<-p.done
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(data []byte) (int, error) { return f(data) }

// stream writes Connect envelopes of JSON to a streaming response.
type stream struct{ w http.ResponseWriter }

type rpcError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func openStream(w http.ResponseWriter) *stream {
	w.Header().Set("Content-Type", "application/connect+json")
	w.WriteHeader(http.StatusOK)
	return &stream{w: w}
}

func (s *stream) send(event map[string]any) { s.write(0, map[string]any{"event": event}) }

// end ends the stream, with err when it failed.
func (s *stream) end(err *rpcError) {
	message := map[string]any{}
	if err != nil {
		message["error"] = err
	}
	s.write(2, message)
}

func (s *stream) write(flags byte, message any) {
	body, _ := json.Marshal(message)
	frame := make([]byte, 5, 5+len(body))
	frame[0] = flags
	binary.BigEndian.PutUint32(frame[1:], uint32(len(body)))
	_, _ = s.w.Write(append(frame, body...))
	_ = http.NewResponseController(s.w).Flush()
}

// fail answers with E2B's error body.
func fail(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": status, "message": message})
}

func randomHex(size int) string {
	random := make([]byte, size)
	_, _ = rand.Read(random)
	return hex.EncodeToString(random)
}
