//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
)

type mcpClient struct {
	t    *testing.T
	in   *io.PipeWriter
	out  *bufio.Reader
	next int
}

// startMCP serves the protocol over pipes with mcpRun replaced by run.
func startMCP(t *testing.T, run func(args []string, stdout, stderr io.Writer) int) *mcpClient {
	saved := mcpRun
	mcpRun = func(_ context.Context, args []string, stdout, stderr io.Writer) int { return run(args, stdout, stderr) }
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- serveMCP(t.Context(), inR, outW); outW.Close() }()
	t.Cleanup(func() {
		inW.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
		mcpRun = saved
	})
	return &mcpClient{t: t, in: inW, out: bufio.NewReader(outR)}
}

func (c *mcpClient) send(line string) {
	if _, err := io.WriteString(c.in, line+"\n"); err != nil {
		c.t.Fatal(err)
	}
}

type mcpReply struct {
	ID     json.RawMessage `json:"id"`
	Result struct {
		ProtocolVersion string            `json:"protocolVersion"`
		Tools           []json.RawMessage `json:"tools"`
		Content         []struct{ Text string }
		IsError         bool
	}
	Error *mcpError
}

func (c *mcpClient) call(method string, params any) mcpReply {
	c.next++
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.next, "method": method, "params": params})
	c.send(string(data))
	return c.read(fmt.Sprint(c.next))
}

func (c *mcpClient) read(id string) mcpReply {
	line, err := c.out.ReadBytes('\n')
	if err != nil {
		c.t.Fatal(err)
	}
	var reply mcpReply
	if err := json.Unmarshal(line, &reply); err != nil || string(reply.ID) != id {
		c.t.Fatalf("reply %s: %v, want id %s", line, err, id)
	}
	return reply
}

func TestMCPListsToolsWithSchemas(t *testing.T) {
	c := startMCP(t, func([]string, io.Writer, io.Writer) int { t.Error("no tool should run"); return 1 })
	if r := c.call("initialize", map[string]any{"protocolVersion": "2025-03-26"}); r.Error != nil || r.Result.ProtocolVersion != "2025-03-26" {
		t.Fatalf("initialize: %+v", r)
	}
	c.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`) // notifications get no reply
	r := c.call("tools/list", nil)
	var names []string
	for _, raw := range r.Result.Tools {
		var tool struct {
			Name        string
			InputSchema struct {
				Type       string
				Properties map[string]any
				Required   []string
			}
		}
		if err := json.Unmarshal(raw, &tool); err != nil {
			t.Fatal(err)
		}
		if tool.InputSchema.Type != "object" || !slices.Contains(tool.InputSchema.Required, "name") || tool.InputSchema.Properties["name"] == nil {
			t.Errorf("tool %s schema: %s", tool.Name, raw)
		}
		names = append(names, tool.Name)
	}
	if want := []string{"create", "exec", "run_task", "task_result", "export", "review", "destroy"}; !slices.Equal(names, want) {
		t.Fatalf("tools = %v, want %v", names, want)
	}
	if r := c.call("resources/list", nil); r.Error == nil || r.Error.Code != -32601 {
		t.Fatalf("unknown method: %+v", r)
	}
	c.send("{not json")
	if r := c.read("null"); r.Error == nil || r.Error.Code != -32700 {
		t.Fatalf("parse error: %+v", r)
	}
}

func TestMCPToolsRunGuardedCLICommands(t *testing.T) {
	var ran [][]string
	c := startMCP(t, func(args []string, stdout, stderr io.Writer) int {
		ran = append(ran, args)
		switch args[0] {
		case "destroy":
			fmt.Fprintln(stderr, `{"code":"dirty_destroy","message":"unexported work; commit and export, or explicitly use --discard","exit_code":125}`)
			return 125
		case "exec":
			fmt.Fprint(stdout, strings.Repeat("x", 2*mcpOutputLimit))
		default:
			fmt.Fprintln(stdout, `{"schema_version":1}`)
		}
		return 0
	})
	call := func(tool string, args any) mcpReply {
		return c.call("tools/call", map[string]any{"name": tool, "arguments": args})
	}
	if r := call("create", map[string]any{"name": "box", "repo": "/src/app", "ref": "main"}); r.Error != nil || r.Result.IsError || r.Result.Content[0].Text != "{\"schema_version\":1}\n" {
		t.Fatalf("create: %+v", r)
	}
	r := call("destroy", map[string]any{"name": "box"})
	if !r.Result.IsError || !strings.Contains(r.Result.Content[0].Text, "dirty_destroy") {
		t.Fatalf("destroy: %+v", r)
	}
	r = call("exec", map[string]any{"name": "box", "command": []string{"go", "test", "./..."}})
	if text := r.Result.Content[0].Text; len(text) > mcpOutputLimit+100 || !strings.HasSuffix(text, fmt.Sprintf("[karibako mcp: %d bytes omitted]", mcpOutputLimit)) {
		t.Fatalf("exec output not capped: %d bytes", len(text))
	}
	call("run_task", map[string]any{"name": "box", "task": "test", "args": []string{"-v"}})
	call("task_result", map[string]any{"name": "box", "run_id": "r1"})
	call("export", map[string]any{"name": "box"})
	call("review", map[string]any{"name": "box"})
	for _, bad := range []map[string]any{
		{"name": "--discard"},
		{"name": "box", "discard": true},
		{},
	} {
		if r := call("destroy", bad); r.Error == nil || r.Error.Code != -32602 {
			t.Fatalf("destroy %v: %+v", bad, r)
		}
	}
	if r := call("run_task", map[string]any{"name": "box", "task": "--cancel"}); r.Error == nil {
		t.Fatalf("option as task name: %+v", r)
	}
	if r := call("shell", map[string]any{"name": "box"}); r.Error == nil {
		t.Fatalf("unknown tool: %+v", r)
	}
	want := [][]string{
		{"create", "box", "--repo", "/src/app", "--ref", "main", "--json"},
		{"destroy", "box"},
		{"exec", "box", "--", "go", "test", "./..."},
		{"task", "box", "--background", "test", "-v"},
		{"task", "box", "--result", "r1", "--json"},
		{"export", "box", "--json"},
		{"review", "box"},
	}
	if !slices.EqualFunc(ran, want, slices.Equal) {
		t.Fatalf("ran %q, want %q", ran, want)
	}
}

func TestCappedBufferKeepsTail(t *testing.T) {
	b := &cappedBuffer{tail: true}
	fmt.Fprint(b, strings.Repeat("a", mcpOutputLimit))
	fmt.Fprint(b, "last line")
	if got := b.String(); !strings.HasPrefix(got, "[karibako mcp: 9 bytes omitted]\n") || !strings.HasSuffix(got, "last line") {
		t.Fatalf("tail = %q...", got[:60])
	}
}
