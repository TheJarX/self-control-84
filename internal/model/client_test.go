package model

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompleteParsesToolCall(t *testing.T) {
	var sawAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path %s", r.URL.Path)
		}
		sawAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"tool_choice":"auto"`) {
			t.Errorf("body %s", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"finish","arguments":{"summary":"done"}}}]}}]}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "secret-token", "local")
	msg, err := c.Complete(context.Background(), []Message{{Role: "user", Content: "hi"}}, []any{})
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Function.Name != "finish" {
		t.Fatalf("%+v", msg)
	}
	if !strings.Contains(msg.ToolCalls[0].Function.Arguments, "done") {
		t.Fatalf("args %s", msg.ToolCalls[0].Function.Arguments)
	}
	if sawAuth != "Bearer secret-token" {
		t.Fatalf("auth %q", sawAuth)
	}
}

func TestEmptyBaseURL(t *testing.T) {
	_, err := New("", "", "m").Complete(context.Background(), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "base_url") {
		t.Fatal(err)
	}
	_, err = New("", "", "m").Stream(context.Background(), nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "base_url") {
		t.Fatal(err)
	}
}

func TestStreamContentDeltas(t *testing.T) {
	var sawStream bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sawStream = strings.Contains(string(body), `"stream":true`)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hel\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	var got []string
	msg, err := New(srv.URL, "", "local").Stream(context.Background(), []Message{{Role: "user", Content: "hi"}}, []any{}, func(d string) error {
		got = append(got, d)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sawStream || msg.Content != "hello" || strings.Join(got, "") != "hello" || msg.Role != "assistant" {
		t.Fatalf("stream %v msg %+v saw %v", got, msg, sawStream)
	}
}

func TestStreamToolCallDeltas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"read_file","arguments":""}}]}}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"pa"}}]}}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"th\":\"a\"}"}}]}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	deltas := 0
	msg, err := New(srv.URL, "", "local").Stream(context.Background(), nil, []any{}, func(string) error {
		deltas++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if deltas != 0 || len(msg.ToolCalls) != 1 {
		t.Fatalf("deltas %d %+v", deltas, msg)
	}
	call := msg.ToolCalls[0]
	if call.ID != "c1" || call.Type != "function" || call.Function.Name != "read_file" || !strings.Contains(call.Function.Arguments, `"path":"a"`) {
		t.Fatalf("%+v", call)
	}
}

func TestCompleteAcceptsStringAndObjectArguments(t *testing.T) {
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, body)
		w.Header().Set("Content-Type", "application/json")
		if len(bodies) == 1 {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[` +
				`{"id":"call_list","type":"function","function":{"name":"list_dir","arguments":{"path":"plan.md"}}},` +
				`{"id":"call_read","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"plan.md\"}"}}` +
				`]}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"done"}}]}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "", "local")
	messages := []Message{{Role: "user", Content: "read the plan"}}
	reply, err := c.Complete(context.Background(), messages, []any{map[string]any{"type": "function"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.ToolCalls) != 2 {
		t.Fatalf("%+v", reply.ToolCalls)
	}
	if reply.ToolCalls[0].Type != "function" || reply.ToolCalls[0].Function.Name != "list_dir" || reply.ToolCalls[0].Function.Arguments != `{"path":"plan.md"}` {
		t.Fatalf("object args %+v", reply.ToolCalls[0])
	}
	if reply.ToolCalls[1].Type != "function" || reply.ToolCalls[1].Function.Name != "read_file" || reply.ToolCalls[1].Function.Arguments != `{"path":"plan.md"}` {
		t.Fatalf("string args %+v", reply.ToolCalls[1])
	}
	messages = append(messages, reply)
	for _, call := range reply.ToolCalls {
		messages = append(messages, Message{Role: "tool", ToolCallID: call.ID, Content: "ok " + call.Function.Name})
	}
	final, err := c.Complete(context.Background(), messages, []any{map[string]any{"type": "function"}})
	if err != nil {
		t.Fatal(err)
	}
	if final.Content != "done" || strings.Contains(string(bodies[1]), "functionfunction") {
		t.Fatalf("final %+v body %s", final, bodies[1])
	}
	assertToolHistory(t, bodies[1], "call_list", "call_read")
}

func TestStreamParallelToolCallsAndHistory(t *testing.T) {
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, body)
		if len(bodies) > 1 {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"listed"}}]}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_list","type":"function","function":{"name":"list_dir","arguments":""}}]}}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"pa"}},{"index":1,"id":"call_read","type":"function","function":{"name":"read_file","arguments":""}}]}}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"th\":\"plan.md\"}"}},{"index":1,"function":{"arguments":"{\"path\":\"plan.md\"}"}}]}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	c := New(srv.URL, "", "local")
	tools := []any{map[string]any{
		"type": "function",
		"function": map[string]any{
			"name": "list_dir",
		},
	}}
	messages := []Message{{Role: "user", Content: "look at plan.md"}}
	reply, err := c.Stream(context.Background(), messages, tools, func(string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.ToolCalls) != 2 {
		t.Fatalf("%+v", reply.ToolCalls)
	}
	for _, call := range reply.ToolCalls {
		if call.Type != "function" {
			t.Fatalf("type %q", call.Type)
		}
	}
	if reply.ToolCalls[0].ID != "call_list" || reply.ToolCalls[0].Function.Name != "list_dir" || reply.ToolCalls[0].Function.Arguments != `{"path":"plan.md"}` {
		t.Fatalf("list %+v", reply.ToolCalls[0])
	}
	if reply.ToolCalls[1].ID != "call_read" || reply.ToolCalls[1].Function.Name != "read_file" || reply.ToolCalls[1].Function.Arguments != `{"path":"plan.md"}` {
		t.Fatalf("read %+v", reply.ToolCalls[1])
	}
	messages = append(messages, reply)
	for _, call := range reply.ToolCalls {
		messages = append(messages, Message{Role: "tool", ToolCallID: call.ID, Content: "ok"})
	}
	final, err := c.Stream(context.Background(), messages, tools, nil)
	if err != nil {
		t.Fatal(err)
	}
	if final.Content != "listed" || strings.Contains(string(bodies[1]), "functionfunction") {
		t.Fatalf("final %+v body %s", final, bodies[1])
	}
	assertToolHistory(t, bodies[1], "call_list", "call_read")
	var sent struct {
		Tools []struct {
			Type     string `json:"type"`
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(bodies[0], &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent.Tools) != 1 || sent.Tools[0].Type != "function" || sent.Tools[0].Function.Name != "list_dir" {
		t.Fatalf("tools %+v", sent.Tools)
	}
}

func TestStreamOmitsToolType(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"list_dir","arguments":"{}"}}]}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	msg, err := New(srv.URL, "", "local").Stream(context.Background(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Type != "function" || msg.ToolCalls[0].Function.Name != "list_dir" {
		t.Fatalf("%+v", msg.ToolCalls)
	}
}

func assertToolHistory(t *testing.T, body []byte, ids ...string) {
	t.Helper()
	var sent struct {
		Messages []Message `json:"messages"`
	}
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent.Messages) != 2+len(ids) {
		t.Fatalf("messages %+v", sent.Messages)
	}
	assistant := sent.Messages[1]
	if assistant.Role != "assistant" || len(assistant.ToolCalls) != len(ids) {
		t.Fatalf("assistant %+v", assistant)
	}
	for i, id := range ids {
		call := assistant.ToolCalls[i]
		if call.Type != "function" || call.ID != id {
			t.Fatalf("call %+v", call)
		}
		var args map[string]any
		if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
			t.Fatalf("arguments %s: %v", call.Function.Arguments, err)
		}
		result := sent.Messages[2+i]
		if result.Role != "tool" || result.ToolCallID != id || result.Content == "" {
			t.Fatalf("result %+v", result)
		}
	}
}

func TestStreamAcceptsJSONBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "hello"}}},
		})
	}))
	defer srv.Close()
	var got string
	msg, err := New(srv.URL, "", "local").Stream(context.Background(), nil, []any{}, func(d string) error {
		got = d
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if msg.Content != "hello" || got != "hello" {
		t.Fatalf("msg %+v got %q", msg, got)
	}
}

func TestStreamHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "bad gateway")
	}))
	defer srv.Close()
	_, err := New(srv.URL, "", "local").Stream(context.Background(), nil, []any{}, nil)
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatal(err)
	}
}

func TestCompleteRetries429ThenSucceeds(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, "rate limited")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer srv.Close()
	msg, err := New(srv.URL, "", "local").Complete(context.Background(), []Message{{Role: "user", Content: "hi"}}, []any{})
	if err != nil {
		t.Fatal(err)
	}
	if hits != 2 || msg.Content != "ok" {
		t.Fatalf("hits=%d msg=%+v", hits, msg)
	}
}
