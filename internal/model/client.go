// Package model talks to an OpenAI-compatible chat completions endpoint.
package model

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const maxRetries = 3

// ToolCall is one function call from the model.
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

// FunctionCall is the name and raw JSON arguments of a tool.
type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// Message is one chat message.
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// Client calls POST {base}/chat/completions.
// Complete waits for the whole reply. Stream delivers text as it arrives.
type Client struct {
	BaseURL string
	APIKey  string
	Model   string
	HTTP    *http.Client
}

// New returns a client with a 120 second timeout.
func New(baseURL, apiKey, modelName string) *Client {
	return &Client{
		BaseURL: baseURL,
		APIKey:  apiKey,
		Model:   modelName,
		HTTP:    &http.Client{Timeout: 120 * time.Second},
	}
}

// Complete sends messages and tools and returns the assistant message.
func (c *Client) Complete(ctx context.Context, messages []Message, tools any) (Message, error) {
	resp, err := c.post(ctx, messages, tools, false)
	if err != nil {
		return Message{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Message{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Message{}, fmt.Errorf("model http %d: %s", resp.StatusCode, clip(string(raw), 500))
	}
	return parseCompletion(raw)
}

// Stream posts with stream=true. onDelta receives each text fragment.
// A JSON body, or a body that is not an event stream, is delivered as one fragment.
// Tool-call fragments are assembled into the returned message and are not passed to onDelta.
func (c *Client) Stream(ctx context.Context, messages []Message, tools any, onDelta func(string) error) (Message, error) {
	resp, err := c.post(ctx, messages, tools, true)
	if err != nil {
		return Message{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		return Message{}, fmt.Errorf("model http %d: %s", resp.StatusCode, clip(string(raw), 500))
	}
	if isEventStream(resp.Header.Get("Content-Type")) {
		return readSSE(resp.Body, onDelta)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Message{}, err
	}
	trim := bytes.TrimSpace(raw)
	if bytes.HasPrefix(trim, []byte("data:")) {
		return readSSE(bytes.NewReader(raw), onDelta)
	}
	msg, err := parseCompletion(raw)
	if err != nil {
		return Message{}, err
	}
	if onDelta != nil && msg.Content != "" {
		if err := onDelta(msg.Content); err != nil {
			return Message{}, err
		}
	}
	return msg, nil
}

func (c *Client) post(ctx context.Context, messages []Message, tools any, stream bool) (*http.Response, error) {
	if c.Model == "" {
		return nil, fmt.Errorf("model name is empty")
	}
	url, err := endpoint(c.BaseURL)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"model":       c.Model,
		"messages":    messages,
		"tools":       tools,
		"tool_choice": "auto",
	}
	if stream {
		payload["stream"] = true
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	ht := c.HTTP
	if ht == nil {
		ht = http.DefaultClient
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if c.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+c.APIKey)
		}
		resp, err := ht.Do(req)
		if err != nil {
			return nil, err
		}
		if !retryableStatus(resp.StatusCode) || attempt >= maxRetries {
			return resp, nil
		}
		delay := retryDelay(attempt, resp.Header.Get("Retry-After"))
		_ = resp.Body.Close()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

func retryableStatus(code int) bool {
	return code == http.StatusTooManyRequests || code >= 500
}

func retryDelay(attempt int, retryAfter string) time.Duration {
	if secs, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second
	}
	return time.Duration(1<<attempt) * time.Second
}

func isEventStream(ct string) bool {
	return strings.Contains(strings.ToLower(ct), "text/event-stream")
}

func parseCompletion(raw []byte) (Message, error) {
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Choices []struct {
			Message rawMessage `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Message{}, fmt.Errorf("model response: %w", err)
	}
	if parsed.Error.Message != "" {
		return Message{}, fmt.Errorf("model error: %s", parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return Message{}, fmt.Errorf("model response has no choices")
	}
	return parsed.Choices[0].Message.Message(), nil
}

type streamChunk struct {
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
	Choices []struct {
		Delta struct {
			Role      string           `json:"role"`
			Content   string           `json:"content"`
			ToolCalls []streamToolCall `json:"tool_calls"`
		} `json:"delta"`
	} `json:"choices"`
}

type streamToolCall struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type callAcc struct {
	id, typ, name, args string
}

func readSSE(r io.Reader, onDelta func(string) error) (Message, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	var content strings.Builder
	var role string
	var calls []callAcc
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk streamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return Message{}, fmt.Errorf("model stream: %w", err)
		}
		if chunk.Error.Message != "" {
			return Message{}, fmt.Errorf("model error: %s", chunk.Error.Message)
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		delta := chunk.Choices[0].Delta
		if delta.Role != "" {
			role = delta.Role
		}
		if delta.Content != "" {
			content.WriteString(delta.Content)
			if onDelta != nil {
				if err := onDelta(delta.Content); err != nil {
					return Message{}, err
				}
			}
		}
		for _, tc := range delta.ToolCalls {
			if tc.Index < 0 {
				continue
			}
			// Do not seed typ. The first delta already sends "function",
			// and appending it onto a seed yields "functionfunction".
			for len(calls) <= tc.Index {
				calls = append(calls, callAcc{})
			}
			acc := &calls[tc.Index]
			acc.id += tc.ID
			acc.typ += tc.Type
			acc.name += tc.Function.Name
			acc.args += tc.Function.Arguments
		}
	}
	if err := sc.Err(); err != nil {
		return Message{}, err
	}
	if role == "" {
		role = "assistant"
	}
	out := Message{Role: role, Content: content.String()}
	for _, acc := range calls {
		args := acc.args
		if strings.TrimSpace(args) == "" {
			args = "{}"
		}
		typ := acc.typ
		if typ == "" {
			typ = "function"
		}
		out.ToolCalls = append(out.ToolCalls, ToolCall{
			ID:   acc.id,
			Type: typ,
			Function: FunctionCall{
				Name:      acc.name,
				Arguments: args,
			},
		})
	}
	return out, nil
}

func endpoint(base string) (string, error) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return "", fmt.Errorf("model base_url is empty")
	}
	return base + "/chat/completions", nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

type rawMessage struct {
	Role      string        `json:"role"`
	Content   string        `json:"content"`
	ToolCalls []rawToolCall `json:"tool_calls"`
}

type rawToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

func (m rawMessage) Message() Message {
	out := Message{Role: m.Role, Content: m.Content}
	if out.Role == "" {
		out.Role = "assistant"
	}
	for _, call := range m.ToolCalls {
		out.ToolCalls = append(out.ToolCalls, ToolCall{
			ID:   call.ID,
			Type: call.Type,
			Function: FunctionCall{
				Name:      call.Function.Name,
				Arguments: argString(call.Function.Arguments),
			},
		})
	}
	return out
}

func argString(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "{}"
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return s
		}
	}
	return string(raw)
}
