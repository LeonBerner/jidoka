package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1mcp"
	"github.com/LeonBerner/jidoka/internal/identity"
)

const (
	mcpDefaultProtocolVersion = "2025-06-18"

	jsonRPCParseError     = -32700
	jsonRPCInvalidRequest = -32600
	jsonRPCMethodNotFound = -32601
	jsonRPCInvalidParams  = -32602
)

var mcpSupportedProtocolVersions = []string{
	"2025-11-25",
	"2025-06-18",
	"2025-03-26",
	"2024-11-05",
}

type jsonRPCRequest struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id,omitempty"`
	Method  string           `json:"method"`
	Params  json.RawMessage  `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id,omitempty"`
	Result  any              `json:"result,omitempty"`
	Error   *jsonRPCError    `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// mcpListedTool is a tool as tools/list sends it.
type mcpListedTool struct {
	Name        string             `json:"name"`
	Description string             `json:"description"`
	InputSchema json.RawMessage    `json:"inputSchema"`
	Annotations mcpToolAnnotations `json:"annotations"`
}

type mcpToolAnnotations struct {
	ReadOnlyHint bool `json:"readOnlyHint"`
}

type mcpCallResult struct {
	Content []mcpContent `json:"content"`
	IsError bool         `json:"isError,omitempty"`
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// mcpCallKey marks a context as the context of a tool call, so a handler can
// tell a call from MCP from one with a token. A header could be set by any
// client.
type mcpCallKey struct{}

// mcpHandler serves the MCP Streamable HTTP endpoint (JSON-RPC 2.0 over POST
// /mcp) using Jidoka's bearer tokens. api is the handler of the Connect API: a
// tool runs the procedure it is generated from through it, so it meets the same
// access check, handler and audit as a call to /api.
func (s *Server) mcpHandler(api http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, errors.New("a bearer token is required"))
			return
		}
		auth, err := s.identity.Authenticate(r.Context(), token)
		if errors.Is(err, identity.ErrNotFound) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, errors.New("invalid token"))
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, s.internal(r.URL.Path, err))
			return
		}
		if auth.Role == identity.RoleAll && publicAuthActive(s.state().config) {
			writeError(w, http.StatusForbidden, errors.New("legacy unscoped role-less tokens are disabled on public deployments; create a typed operator token"))
			return
		}
		if !identity.AllowsScope(auth.Role, auth.Scope, identity.ScopeRead) {
			writeError(w, http.StatusForbidden, fmt.Errorf("token %q is a %s token and cannot use MCP", auth.Name, auth.Role))
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, errors.New("MCP endpoint only accepts POST"))
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, jsonRPCErrorResponse(nil, jsonRPCParseError, fmt.Sprintf("read request body: %v", err)))
			return
		}
		trimmed := bytes.TrimSpace(body)
		if len(trimmed) == 0 {
			writeJSON(w, http.StatusBadRequest, jsonRPCErrorResponse(nil, jsonRPCParseError, "empty JSON-RPC request"))
			return
		}

		if trimmed[0] == '[' {
			var rawBatch []json.RawMessage
			if err := json.Unmarshal(trimmed, &rawBatch); err != nil {
				writeJSON(w, http.StatusBadRequest, jsonRPCErrorResponse(nil, jsonRPCParseError, fmt.Sprintf("invalid JSON: %v", err)))
				return
			}
			if len(rawBatch) == 0 {
				writeJSON(w, http.StatusBadRequest, jsonRPCErrorResponse(nil, jsonRPCInvalidRequest, "empty JSON-RPC batch"))
				return
			}
			responses := make([]jsonRPCResponse, 0, len(rawBatch))
			for _, raw := range rawBatch {
				if response, ok := s.dispatchMCPRaw(api, r, raw); ok {
					responses = append(responses, response)
				}
			}
			if len(responses) == 0 {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			writeJSON(w, http.StatusOK, responses)
			return
		}

		response, ok := s.dispatchMCPRaw(api, r, trimmed)
		if !ok {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, http.StatusOK, response)
	}
}

func jsonRPCErrorResponse(id *json.RawMessage, code int, message string) jsonRPCResponse {
	return jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &jsonRPCError{Code: code, Message: message},
	}
}

func (s *Server) dispatchMCPRaw(api http.Handler, r *http.Request, raw []byte) (jsonRPCResponse, bool) {
	var request jsonRPCRequest
	if err := json.Unmarshal(raw, &request); err != nil {
		return jsonRPCErrorResponse(nil, jsonRPCParseError, fmt.Sprintf("invalid JSON: %v", err)), true
	}
	if request.JSONRPC != "2.0" || request.Method == "" {
		return jsonRPCErrorResponse(request.ID, jsonRPCInvalidRequest, "jsonrpc must be \"2.0\" and method is required"), true
	}
	// JSON-RPC notifications omit "id" and receive no response body.
	if request.ID == nil {
		return jsonRPCResponse{}, false
	}
	return s.dispatchMCPRequest(api, r, request), true
}

func (s *Server) dispatchMCPRequest(api http.Handler, r *http.Request, request jsonRPCRequest) jsonRPCResponse {
	switch request.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(request.Params) > 0 && string(bytes.TrimSpace(request.Params)) != "null" {
			if err := json.Unmarshal(request.Params, &params); err != nil {
				return jsonRPCErrorResponse(request.ID, jsonRPCInvalidParams, fmt.Sprintf("invalid initialize params: %v", err))
			}
		}
		version := mcpDefaultProtocolVersion
		if slices.Contains(mcpSupportedProtocolVersions, params.ProtocolVersion) {
			version = params.ProtocolVersion
		}
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      request.ID,
			Result: map[string]any{
				"protocolVersion": version,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{
					"name":    "jidoka",
					"version": s.version,
				},
			},
		}
	case "ping":
		return jsonRPCResponse{JSONRPC: "2.0", ID: request.ID, Result: map[string]any{}}
	case "tools/list":
		tools := make([]mcpListedTool, 0, len(jidokav1mcp.Tools))
		for _, tool := range jidokav1mcp.Tools {
			tools = append(tools, mcpListedTool{
				Name:        tool.Name,
				Description: tool.Description,
				InputSchema: tool.InputSchema,
				Annotations: mcpToolAnnotations{ReadOnlyHint: tool.ReadOnly},
			})
		}
		return jsonRPCResponse{JSONRPC: "2.0", ID: request.ID, Result: map[string]any{"tools": tools}}
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(request.Params, &params); err != nil || params.Name == "" {
			return jsonRPCErrorResponse(request.ID, jsonRPCInvalidParams, "tools/call requires a tool name")
		}
		index := slices.IndexFunc(jidokav1mcp.Tools, func(tool jidokav1mcp.Tool) bool { return tool.Name == params.Name })
		if index < 0 {
			return jsonRPCErrorResponse(request.ID, jsonRPCInvalidParams, fmt.Sprintf("unknown tool %q", params.Name))
		}
		return jsonRPCResponse{JSONRPC: "2.0", ID: request.ID, Result: callMCPTool(api, r, jidokav1mcp.Tools[index], params.Arguments)}
	default:
		return jsonRPCErrorResponse(request.ID, jsonRPCMethodNotFound, fmt.Sprintf("method %q not found", request.Method))
	}
}

// callMCPTool runs the Connect procedure a tool is generated from, as the
// caller of r, and returns the response as the tool's text. A failure of any
// kind is a tool error that says what it was, so the caller can read it and try
// again.
func callMCPTool(api http.Handler, r *http.Request, tool jidokav1mcp.Tool, arguments json.RawMessage) mcpCallResult {
	method, err := procedureMethod(tool.Procedure)
	if err != nil {
		return mcpToolError(err.Error())
	}
	input, err := newMessage(method.Input())
	if err != nil {
		return mcpToolError(err.Error())
	}
	if arguments = bytes.TrimSpace(arguments); len(arguments) == 0 || string(arguments) == "null" {
		arguments = []byte("{}")
	}
	if err := (protojson.UnmarshalOptions{}).Unmarshal(arguments, input); err != nil {
		return mcpToolError("invalid arguments: " + err.Error())
	}
	body, err := protojson.Marshal(input)
	if err != nil {
		return mcpToolError(err.Error())
	}

	// Only what the call needs comes along: who is calling, and from where. No
	// cookie does, so a call is always the bearer token's.
	call, err := http.NewRequestWithContext(context.WithValue(r.Context(), mcpCallKey{}, true), http.MethodPost, "/api"+tool.Procedure, bytes.NewReader(body))
	if err != nil {
		return mcpToolError(err.Error())
	}
	call.Header.Set("Content-Type", "application/json")
	call.Header.Set("Authorization", r.Header.Get("Authorization"))
	call.Header["X-Forwarded-For"] = r.Header.Values("X-Forwarded-For")
	call.RemoteAddr, call.Host, call.TLS = r.RemoteAddr, r.Host, r.TLS
	recorder := httptest.NewRecorder()
	api.ServeHTTP(recorder, call)

	if recorder.Code != http.StatusOK {
		return mcpToolError(connectErrorText(recorder.Code, recorder.Body.Bytes()))
	}
	output, err := newMessage(method.Output())
	if err != nil {
		return mcpToolError(err.Error())
	}
	if err := (protojson.UnmarshalOptions{}).Unmarshal(recorder.Body.Bytes(), output); err != nil {
		return mcpToolError(err.Error())
	}
	encoded, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(output)
	if err != nil {
		return mcpToolError(err.Error())
	}
	// protojson varies its whitespace on purpose. The text is the same on every call.
	var text bytes.Buffer
	if err := json.Compact(&text, encoded); err != nil {
		return mcpToolError(err.Error())
	}
	return mcpCallResult{Content: []mcpContent{{Type: "text", Text: text.String()}}}
}

// procedureMethod is the method a procedure such as /jidoka.v1.JobService/GetJob
// names.
func procedureMethod(procedure string) (protoreflect.MethodDescriptor, error) {
	service, method, _ := strings.Cut(strings.TrimPrefix(procedure, "/"), "/")
	descriptor, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(service + "." + method))
	if err != nil {
		return nil, err
	}
	if m, ok := descriptor.(protoreflect.MethodDescriptor); ok {
		return m, nil
	}
	return nil, fmt.Errorf("%s is not a method", procedure)
}

func newMessage(descriptor protoreflect.MessageDescriptor) (protoreflect.ProtoMessage, error) {
	kind, err := protoregistry.GlobalTypes.FindMessageByName(descriptor.FullName())
	if err != nil {
		return nil, err
	}
	return kind.New().Interface(), nil
}

// connectErrorText is a refusal of a Connect call as one line, such as
// "not_found: job not found". It is the code and message of the Connect error
// body, or the status when the body is not one.
func connectErrorText(status int, body []byte) string {
	var failure struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &failure) == nil && failure.Code != "" {
		return failure.Code + ": " + failure.Message
	}
	return fmt.Sprintf("%d %s", status, http.StatusText(status))
}

func mcpToolError(message string) mcpCallResult {
	return mcpCallResult{
		Content: []mcpContent{{Type: "text", Text: message}},
		IsError: true,
	}
}
