//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/junzhengca/karibako/internal/vm"
)

// mcpOutputLimit caps each captured stream in a tool result.
const mcpOutputLimit = 64 << 10

type mcpArgs struct {
	Name    string   `json:"name"`
	Repo    string   `json:"repo"`
	Ref     string   `json:"ref"`
	Command []string `json:"command"`
	Task    string   `json:"task"`
	Args    []string `json:"args"`
	RunID   string   `json:"run_id"`
}

// valid reports whether a required field is set and cannot be read as a CLI option.
func (a mcpArgs) valid(field string) bool {
	switch field {
	case "name":
		return vm.ValidName(a.Name)
	case "repo":
		return a.Repo != ""
	case "command":
		return len(a.Command) > 0 && a.Command[0] != ""
	case "task":
		return a.Task != "" && !strings.HasPrefix(a.Task, "-")
	case "run_id":
		return a.RunID != "" && !strings.HasPrefix(a.RunID, "-")
	}
	return false
}

var mcpProperties = map[string]any{
	"name":    map[string]any{"type": "string", "description": "Sandbox name."},
	"repo":    map[string]any{"type": "string", "description": "Path to a Git checkout on the host."},
	"ref":     map[string]any{"type": "string", "description": "Commit or ref to import. Defaults to HEAD."},
	"command": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "minItems": 1, "description": "Program and arguments to run in /workspace."},
	"task":    map[string]any{"type": "string", "description": "Task name from the project manifest."},
	"args":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Extra task arguments."},
	"run_id":  map[string]any{"type": "string", "description": "Run ID printed by run_task."},
}

type mcpTool struct {
	name, description  string
	required, optional []string
	cli                func(mcpArgs) []string
}

func (t mcpTool) MarshalJSON() ([]byte, error) {
	props := map[string]any{}
	for _, p := range append(append([]string{}, t.required...), t.optional...) {
		props[p] = mcpProperties[p]
	}
	return json.Marshal(map[string]any{"name": t.name, "description": t.description, "inputSchema": map[string]any{
		"type": "object", "properties": props, "required": t.required, "additionalProperties": false,
	}})
}

// mcpTools is deliberately narrow: no --discard, shells, forwards, or host grants.
var mcpTools = []mcpTool{
	{"create", "Create and start a sandbox from a Git checkout on the host. Returns the create JSON document.", []string{"name", "repo"}, []string{"ref"},
		func(a mcpArgs) []string {
			args := []string{"create", a.Name, "--repo", a.Repo}
			if a.Ref != "" {
				args = append(args, "--ref", a.Ref)
			}
			return append(args, "--json")
		}},
	{"exec", "Run a command in the sandbox's /workspace and return its output and exit status.", []string{"name", "command"}, nil,
		func(a mcpArgs) []string { return append([]string{"exec", a.Name, "--"}, a.Command...) }},
	{"run_task", "Start a manifest task in the background. Returns the run ID.", []string{"name", "task"}, []string{"args"},
		func(a mcpArgs) []string { return append([]string{"task", a.Name, "--background", a.Task}, a.Args...) }},
	{"task_result", "Read a background task's state, exit status, and output as JSON.", []string{"name", "run_id"}, nil,
		func(a mcpArgs) []string { return []string{"task", a.Name, "--result", a.RunID, "--json"} }},
	{"export", "Export new commits and artifacts from the sandbox. Returns the export receipt as JSON.", []string{"name"}, nil,
		func(a mcpArgs) []string { return []string{"export", a.Name, "--json"} }},
	{"review", "Show the diff of the sandbox's latest export.", []string{"name"}, nil,
		func(a mcpArgs) []string { return []string{"review", a.Name} }},
	{"destroy", "Destroy the sandbox. Refuses with dirty_destroy while it has unexported work.", []string{"name"}, nil,
		func(a mcpArgs) []string { return []string{"destroy", a.Name} }},
}

// mcpRun runs one CLI command in a child process so its output cannot reach the protocol stream.
var mcpRun = func(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	exe, err := os.Executable()
	if err == nil {
		cmd := exec.CommandContext(ctx, exe, append([]string{"--error-format=json"}, args...)...)
		cmd.Stdout, cmd.Stderr = stdout, stderr
		err = cmd.Run()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// cappedBuffer keeps the first (or, with tail, the last) mcpOutputLimit bytes written.
type cappedBuffer struct {
	data    []byte
	omitted int
	tail    bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.tail {
		b.data = append(b.data, p...)
		if over := len(b.data) - mcpOutputLimit; over > 0 {
			b.omitted += over
			b.data = b.data[over:]
		}
		return len(p), nil
	}
	keep := max(0, min(len(p), mcpOutputLimit-len(b.data)))
	b.data = append(b.data, p[:keep]...)
	b.omitted += len(p) - keep
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	if b.omitted == 0 {
		return string(b.data)
	}
	note := fmt.Sprintf("[karibako mcp: %d bytes omitted]", b.omitted)
	if b.tail {
		return note + "\n" + string(b.data)
	}
	return string(b.data) + "\n" + note
}

type mcpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// serveMCP answers newline-delimited JSON-RPC 2.0 requests until in closes.
func serveMCP(ctx context.Context, in io.Reader, out io.Writer) error {
	r, enc := bufio.NewReader(in), json.NewEncoder(out)
	for {
		line, readErr := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			var result any
			var rpcErr *mcpError
			if err := json.Unmarshal(line, &req); err != nil {
				req.ID, rpcErr = json.RawMessage("null"), &mcpError{-32700, "parse error"}
			} else {
				result, rpcErr = handleMCP(ctx, req.Method, req.Params)
			}
			if len(req.ID) > 0 { // requests without an ID are notifications and get no reply
				resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
				if rpcErr != nil {
					resp["error"] = rpcErr
				} else {
					resp["result"] = result
				}
				if err := enc.Encode(resp); err != nil {
					return err
				}
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func handleMCP(ctx context.Context, method string, params json.RawMessage) (any, *mcpError) {
	switch method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = "2025-06-18"
		}
		return map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "karibako", "version": version},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": mcpTools}, nil
	case "tools/call":
		return callMCPTool(ctx, params)
	}
	if strings.HasPrefix(method, "notifications/") {
		return nil, nil
	}
	return nil, &mcpError{-32601, "method not found: " + method}
}

func callMCPTool(ctx context.Context, params json.RawMessage) (any, *mcpError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &mcpError{-32602, "invalid params: " + err.Error()}
	}
	for _, tool := range mcpTools {
		if tool.name != p.Name {
			continue
		}
		var args mcpArgs
		if len(p.Arguments) > 0 {
			dec := json.NewDecoder(bytes.NewReader(p.Arguments))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&args); err != nil {
				return nil, &mcpError{-32602, "invalid arguments: " + err.Error()}
			}
		}
		for _, field := range tool.required {
			if !args.valid(field) {
				return nil, &mcpError{-32602, "invalid or missing argument: " + field}
			}
		}
		stdout, stderr := &cappedBuffer{}, &cappedBuffer{tail: true}
		status := mcpRun(ctx, tool.cli(args), stdout, stderr)
		content := []map[string]string{}
		for _, text := range []string{stdout.String(), stderr.String()} {
			if text != "" {
				content = append(content, map[string]string{"type": "text", "text": text})
			}
		}
		if status != 0 {
			content = append(content, map[string]string{"type": "text", "text": fmt.Sprintf("exit status %d", status)})
		}
		return map[string]any{"content": content, "isError": status != 0}, nil
	}
	return nil, &mcpError{-32602, "unknown tool: " + p.Name}
}
