// Package tools hosts majortom-specific tools that are not provided by cortex:
// stdio MCP servers, planning and small runtime helpers.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/xichan96/cortex/agent/types"

	"github.com/xichan96/majortom/internal/config"
)

// mcpTool 是 MCP server 暴露的一个工具定义。
type mcpTool struct {
	FullName    string
	Server      string
	ToolName    string
	Description string
	Schema      json.RawMessage
}

type mcpRPCResponse struct {
	id     int
	result json.RawMessage
	errMsg string
}

type mcpConn struct {
	cfg    config.MCPServerConfig
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser

	writeMu sync.Mutex
	seq     int
	mu      sync.Mutex // guards pending/closed and tools list mutations
	pending map[int]chan mcpRPCResponse
	closed  chan struct{}
	once    sync.Once
	tools   []mcpTool
}

type callIDContextKey struct{}

// WithCallID attaches the current tool call id to ctx so MCP observations can
// attribute their spans to the owning tool call.
func WithCallID(ctx context.Context, callID string) context.Context {
	trimmed := strings.TrimSpace(callID)
	if trimmed == "" {
		return ctx
	}
	return context.WithValue(ctx, callIDContextKey{}, trimmed)
}

// CallIDFromContext returns the tool call id attached by WithCallID.
func CallIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(callIDContextKey{}).(string)
	return id
}

// MCPManager 管理 stdio MCP 连接（JSON-RPC）。
type MCPManager struct {
	mu           sync.Mutex
	conns        []*mcpConn
	active       map[string]bool
	tools        []mcpTool
	Observe      func(name string, dur time.Duration, ok bool, callID string)
	ObserveStart func(name, callID string)
}

func NewMCPManager(cfgs []config.MCPServerConfig) *MCPManager {
	m := &MCPManager{active: map[string]bool{}}
	for _, cfg := range cfgs {
		if strings.TrimSpace(cfg.Command) == "" || strings.TrimSpace(cfg.Name) == "" {
			continue
		}
		_ = m.connect(cfg)
	}
	return m
}

func (m *MCPManager) observe(name string, start time.Time, ok bool, callID string) {
	if m == nil || m.Observe == nil {
		return
	}
	m.Observe(name, time.Since(start), ok, callID)
}

func (m *MCPManager) observeStart(name, callID string) {
	if m == nil || m.ObserveStart == nil {
		return
	}
	m.ObserveStart(name, callID)
}

func (m *MCPManager) connect(cfg config.MCPServerConfig) error {
	start := time.Now()
	cmd := exec.Command(cfg.Command, cfg.Args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		m.observe("connect", start, false, "")
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		m.observe("connect", start, false, "")
		return err
	}
	if err := cmd.Start(); err != nil {
		m.observe("connect", start, false, "")
		return err
	}
	c := &mcpConn{
		cfg:     cfg,
		cmd:     cmd,
		stdin:   stdin,
		stdout:  stdout,
		pending: make(map[int]chan mcpRPCResponse),
		closed:  make(chan struct{}),
	}
	go c.readLoop()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := c.request(ctx, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "majortom", "version": "dev"},
	}); err != nil {
		_ = cmd.Process.Kill()
		m.observe("connect", start, false, "")
		return err
	}
	_ = c.notify("notifications/initialized", map[string]any{})
	res, err := c.request(ctx, "tools/list", map[string]any{})
	if err != nil {
		_ = cmd.Process.Kill()
		m.observe("connect", start, false, "")
		return err
	}
	var list struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(res, &list); err != nil {
		_ = cmd.Process.Kill()
		m.observe("connect", start, false, "")
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range list.Tools {
		if t.Name == "" {
			continue
		}
		schema := t.InputSchema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		mt := mcpTool{
			FullName:    "mcp__" + cfg.Name + "__" + t.Name,
			Server:      cfg.Name,
			ToolName:    t.Name,
			Description: t.Description,
			Schema:      schema,
		}
		c.tools = append(c.tools, mt)
		m.tools = append(m.tools, mt)
	}
	m.conns = append(m.conns, c)
	m.observe("connect", start, true, "")
	return nil
}

// readLoop is the single reader for a connection. A persistent json.Decoder
// is required: creating a new decoder per request can drop bytes buffered by
// the previous decoder when the server writes multiple frames in one read.
func (c *mcpConn) readLoop() {
	dec := json.NewDecoder(c.stdout)
	for {
		var msg struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := dec.Decode(&msg); err != nil {
			c.closeWithError("MCP connection closed: " + err.Error())
			return
		}
		if msg.ID == 0 {
			continue // notification
		}
		c.mu.Lock()
		ch := c.pending[msg.ID]
		delete(c.pending, msg.ID)
		c.mu.Unlock()
		if ch == nil {
			continue
		}
		resp := mcpRPCResponse{id: msg.ID, result: msg.Result}
		if msg.Error != nil {
			resp.errMsg = msg.Error.Message
		}
		select {
		case ch <- resp:
		default:
		}
	}
}

func (c *mcpConn) closeWithError(reason string) {
	c.once.Do(func() {
		c.mu.Lock()
		for id, ch := range c.pending {
			select {
			case ch <- mcpRPCResponse{id: id, errMsg: reason}:
			default:
			}
			delete(c.pending, id)
		}
		close(c.closed)
		c.mu.Unlock()
	})
}

func (c *mcpConn) notify(method string, params any) error {
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err := c.stdin.Write(append(raw, '\n'))
	return err
}

func (c *mcpConn) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ch := make(chan mcpRPCResponse, 1)
	c.mu.Lock()
	select {
	case <-c.closed:
		c.mu.Unlock()
		return nil, fmt.Errorf("MCP connection closed")
	default:
	}
	c.seq++
	id := c.seq
	c.pending[id] = ch
	c.mu.Unlock()

	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	c.writeMu.Lock()
	_, err := c.stdin.Write(append(raw, '\n'))
	c.writeMu.Unlock()
	if err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case resp := <-ch:
		if resp.errMsg != "" {
			return nil, fmt.Errorf("mcp error: %s", resp.errMsg)
		}
		return resp.result, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	case <-c.closed:
		return nil, fmt.Errorf("MCP connection closed")
	}
}

func (m *MCPManager) callTool(ctx context.Context, fullName string, input map[string]any) (string, error) {
	start := time.Now()
	callID := CallIDFromContext(ctx)
	if m == nil {
		return "", fmt.Errorf("MCP is not configured")
	}
	m.mu.Lock()
	var target *mcpTool
	for i := range m.tools {
		if m.tools[i].FullName == fullName {
			target = &m.tools[i]
			break
		}
	}
	conns := append([]*mcpConn(nil), m.conns...)
	m.mu.Unlock()
	if target == nil {
		m.observe(fullName, start, false, callID)
		return "", fmt.Errorf("unknown MCP tool: %s", fullName)
	}
	if input == nil {
		input = map[string]any{}
	}
	for _, c := range conns {
		if c.cfg.Name != target.Server {
			continue
		}
		m.observeStart(fullName, callID)
		res, err := c.request(ctx, "tools/call", map[string]any{"name": target.ToolName, "arguments": input})
		m.observe(fullName, start, err == nil, callID)
		if err != nil {
			return "", fmt.Errorf("MCP call failed: %w", err)
		}
		return string(res), nil
	}
	m.observe(fullName, start, false, callID)
	return "", fmt.Errorf("MCP server not connected: %s", target.Server)
}

// Tools 返回所有 MCP 工具（已包装为 cortex Tool）。
func (m *MCPManager) Tools() []types.Tool {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]types.Tool, 0, len(m.tools))
	for i := range m.tools {
		out = append(out, &mcpCortexTool{name: m.tools[i].FullName, desc: m.tools[i].Description, schema: m.tools[i].Schema, mgr: m})
	}
	return out
}

// ToolNames 返回所有 MCP 工具名。
func (m *MCPManager) ToolNames() []string {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.tools))
	for _, t := range m.tools {
		out = append(out, t.FullName)
	}
	return out
}

func (m *MCPManager) Close() {
	if m == nil {
		return
	}
	for _, c := range m.conns {
		if c.cmd != nil && c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
	}
}

type mcpCortexTool struct {
	name   string
	desc   string
	schema json.RawMessage
	mgr    *MCPManager
}

func (t *mcpCortexTool) Name() string        { return t.name }
func (t *mcpCortexTool) Description() string { return t.desc }
func (t *mcpCortexTool) Schema() map[string]interface{} {
	var schema map[string]interface{}
	if len(t.schema) > 0 {
		_ = json.Unmarshal(t.schema, &schema)
	}
	if schema == nil {
		schema = map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	}
	return schema
}
func (t *mcpCortexTool) Metadata() types.ToolMetadata {
	return types.ToolMetadata{ToolType: "mcp", SourceNodeName: t.name}
}
func (t *mcpCortexTool) Execute(ctx context.Context, input map[string]interface{}) (interface{}, error) {
	return t.mgr.callTool(ctx, t.name, input)
}

// NewGetTimeTool 返回当前时间工具。
func NewGetTimeTool() types.Tool { return &getTimeTool{} }

type getTimeTool struct{}

func (t *getTimeTool) Name() string { return "get_time" }
func (t *getTimeTool) Description() string {
	return "Get the current time (including timezone and Unix timestamp)."
}
func (t *getTimeTool) Schema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"format": map[string]interface{}{"type": "string", "description": "optional Go time format"},
		},
	}
}
func (t *getTimeTool) Metadata() types.ToolMetadata {
	return types.ToolMetadata{ToolType: "builtin", SourceNodeName: "get_time", ConcurrencySafe: true}
}
func (t *getTimeTool) Execute(_ context.Context, input map[string]interface{}) (interface{}, error) {
	now := timeNow()
	if format, ok := input["format"].(string); ok && strings.TrimSpace(format) != "" {
		return now.Format(format), nil
	}
	rawOut, _ := json.Marshal(map[string]any{
		"time": now.Format("2006-01-02T15:04:05Z07:00"), "utc": now.UTC().Format("2006-01-02T15:04:05Z"),
		"unix": now.Unix(), "weekday": now.Weekday().String(),
	})
	return string(rawOut), nil
}
