package mllm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"uuid"
)

func (e *E) fixup() {
	if e.Model == "" {
		e.Model = Defaults.DefaultModel
	}
	if (e.Host.Scheme == "" || e.Host.Host == "") && Defaults.DefaultHost != "" {
		u, err := url.Parse(Defaults.DefaultHost)
		if err != nil {
			slog.Error("no host and no default host")
		} else {
			e.Host = *u
		}
	}
}

// Stream with handlers(only) or to [E.Writer], calls [E.Do]
//
// Like all [E] methods, uses stream mode with /v1/chat/completions endpoint.
func (e E) Stream(ctx context.Context, messages []Message, think any, handlers ...StreamHandler) error {
	if len(messages) == 0 {
		return Errorf("%w", ErrNoConvo)
	}
	e.fixup()
	if e := e.ValidateConfig(think); e != nil {
		return Errorf("%w", e)
	}
	creq := e.NewRequest(messages, think) // uses 'think'
	if creq == nil {
		return Errorf("could not create request")
	}
	if think == nil && creq.Think != nil { // creq think should be same nilness
		return fmt.Errorf("internal error, think is not think")
	}
	id := uuid.New()
	if e.PreRequest != nil {
		if err := e.PreRequest(id, creq); err != nil {
			return Errorf("%w", err)
		}
	}
	streamerr := Stream(ctx, *creq, e.Do, handlers...)
	if e.PostRequest != nil {
		if err := e.PostRequest(id, streamerr); err != nil {
			streamerr = errors.Join(streamerr, Errorf("%w", err))
		}
	}
	return streamerr
}

func Stream(ctx context.Context, creq ChatRequest,
	streamFunc func(ctx context.Context, creq ChatRequest, handlers ...StreamHandler) error,
	handlers ...StreamHandler,
) error {
	if err := streamFunc(ctx, creq, handlers...); err != nil {
		return Errorf("%w", err)
	}
	return nil
}

// MultiChat returns a threaded ChatMessage from given ChatMessages (not Messages like [E.MultiChat2])
// (with 'from' as [E.From] in 'thread' [E.ThreadID])
//
// For Messages input see [E.MultiChat2]
//
// Like all [E] methods, uses stream mode with /v1/chat/completions endpoint.
func (e E) MultiChat(ctx context.Context, messages ChatMessages, think any) (ChatMessage, error) {
	x, err := e.Get(ctx, messages.ToMessages(), think)
	// still make empty chat message to hold the usage if any
	cm := *x.Message.ToThreadMessage(e.From, e.ThreadID)
	cm.Stats = x.Stats
	return cm, err
}

// MultiChat2 returns a threaded ChatMessage from given Messages (not ChatMessages like [E.MultiChat])
// (with 'from' as [E.From] in 'thread' [E.ThreadID])
//
// For ChatMessages input see [E.MultiChat]
//
// Like all [E] methods, uses stream mode with /v1/chat/completions endpoint.
func (e E) MultiChat2(ctx context.Context, messages Messages, think any) (ChatMessage, error) {
	x, err := e.Get(ctx, messages, think)
	cm := *x.Message.ToThreadMessage(e.From, e.ThreadID)
	cm.Stats = x.Stats
	return cm, err
}

// GetMessage is [E.Get] but only message.
//
// Like all [E] methods, uses stream mode with /v1/chat/completions endpoint.
func (e E) GetMessage(ctx context.Context, messages Messages, think any) (Message, error) {
	x, err := e.Get(ctx, messages, think)
	return x.Message, err
}

// Get calls [E.Stream] with a new [StreamHandler] and waits until finished, returning the full ChatResponse
//
// Uses [E.Stream], writes stream text to [E.Writer] if non-nil, returns full [ChatResponse]
//
// Like all [E] methods, uses stream mode with /v1/chat/completions endpoint.
func (e E) Get(ctx context.Context, messages []Message, think any) (ChatResponse, error) {
	e.fixup()
	if e := e.ValidateConfig(think); e != nil {
		return ChatResponse{}, Errorf("validate: %w", e)
	}

	// Get collects it's own ChatResponse.
	// If you use StreamHandler(s) you do not need [E.Get] (use [E.Stream] directly).
	var chatResp ChatResponse
	// add an output for printing the stream to terminal (stderr, stdout, a file, etc...)
	var handlers []StreamHandler
	if len(e.Handlers) == 0 && !e.StreamWriter.IsEmpty() {
		handlers = []StreamHandler{e.StreamWriter.New()}
	} else {
		handlers = []StreamHandler{} // no writer, must be printing elsewhere
	}

	// add this chatResp StreamHandler to collect response for returning
	handlers = append(handlers, chatResp.Handler)
	if len(e.Handlers) != 0 {
		handlers = append(handlers, e.Handlers...)
	}

	// stream it
	err := e.Stream(ctx, messages, think, handlers...)
	if err != nil {
		return chatResp, Errorf("Stream: %w", err)
	}
	return chatResp, nil
}

// Generate helper, uses [E.GetMessage] ([E.Get]) with a new conversation.
//
// Like all [E] methods, uses stream mode with /v1/chat/completions endpoint.
//
// Deprecated: use [E.Single]
func (e E) Generate(ctx context.Context, sys string, usr string, think any) (Message, error) {
	return e.Single(ctx, sys, usr, think)
}

// Single message helper for strings, uses [E.GetMessage] ([E.Get]) with a new conversation.
//
// Like all [E] methods, uses stream mode with /v1/chat/completions endpoint.
func (e E) Single(ctx context.Context, sys string, usr string, think any) (Message, error) {
	return e.GetMessage(ctx, Messages{
		{Role: "system", Content: sys},
		{Role: "user", Content: usr},
	}, think)
}

// StreamBG uses [E.Stream], closing ch after streaming is finished, sending non-nil error to the channel
//
// *does not add handlers*
func (e E) StreamBG(ctx context.Context, messages []Message, think any, handlers ...StreamHandler) chan error {
	ch := make(chan error, 1)
	go func() {
		err := e.Stream(ctx, messages, think, handlers...)
		ch <- err // may be nil
		close(ch)
	}()
	return ch
}

// GenerateText uses StreamHandlers (which are normally made for /v1/chat/completions responses)
//
// StreamHandlers can find the text in cr.Content
func (e E) GenerateText(ctx context.Context, s string, handlers ...StreamHandler) error {
	if len(handlers) == 0 && e.StreamWriter.Writer != nil {
		handlers = []StreamHandler{e.StreamWriter.New()}
	}
	if len(handlers) == 0 && s != "" {
		return Errorf("no handlers")
	}
	greq := GenerateRequest{
		Model:     e.Model,
		Prompt:    s,
		Stream:    true,
		KeepAlive: DefaultKeepAlive,
		Options:   e.Options,
	}
	js, err := json.Marshal(greq)
	if err != nil {
		return Errorf("%w", err)
	}

	req, err := e.request(http.MethodPost, "/v1/completions", bytes.NewReader(js))
	if err != nil {
		return Errorf("%w", err)
	}
	client := e.Client
	if client == nil {
		client = http.DefaultClient
	}

	for k, v := range e.Headers {
		req.Header.Set(k, v)
	}
	if e.Options != nil && e.Options.Debug > 1 {
		Slog().Debug("sending generate request", "method", req.Method, "url", req.URL)
	}
	resp, err := client.Do(req)
	if err != nil {
		return Errorf("%w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if e.Options != nil && e.Options.Debug > 1 {
		Slog().Debug("got generate response headers", "status", resp.Status, "code", resp.StatusCode, "headers", resp.Header)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return Errorf("unexpected status code: %d (%s) %s", resp.StatusCode, resp.Status, string(b))
	}

	// Stream
	err = greq.ReadGenStream(ctx, e, resp.Body, handlers...)
	if err != nil {
		return Errorf("%w", err)
	}

	return nil
}

// GenerateRequest for /v1/completions endpoint
//
// (see [ChatRequest])
type GenerateRequest struct {
	Model     string `json:"model,omitempty"`
	Prompt    string `json:"prompt"`
	Stream    bool   `json:"stream"`
	KeepAlive int    `json:"keep_alive,omitempty"`
	*Options  `gorm:"type:jsonb;serializer:json;default:null"`
}

// ReadGenStream handles reading the body after sending a GenerateRequest,
// similar to [E.Read]
//
// Behind GenerateRequest to keep the exported API simple
func (GenerateRequest) ReadGenStream(ctx context.Context, e E, lines io.Reader, handlers ...StreamHandler) error {
	//var buf bytes.Buffer
	//	lines = io.TeeReader(lines, &buf)
	reader := bufio.NewReader(lines)
	var last ChatResponse
	for {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return Errorf("ReadStream: %q: %w", e.Host.Host, err)
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if bytes.Equal(line, []byte("data: [DONE]")) {
			break
		}
		if post, ok := bytes.CutPrefix(line, []byte("data: ")); ok {
			line = bytes.TrimSpace(post)
		}

		var cr ChatResponse // (its not a real chat response)

		// example lines
		// println("line:", string(line))
		// line: data: {"id":"cmpl-601","object":"text_completion","created":1796389375,"choices":[{"text":"   ","index":0,"finish_reason":null}],"model":"gemma4:26b","system_fingerprint":"fp_ollama"}
		// line: data: {"id":"cmpl-601","object":"text_completion","created":1796389375,"choices":[{"text":"Chat","index":0,"finish_reason":null}],"model":"gemma4:26b","system_fingerprint":"fp_ollama"}
		// line: data: {"id":"cmpl-601","object":"text_completion","created":1796389375,"choices":[{"text":"","index":0,"finish_reason":"stop"}],"model":"gemma4:26b","system_fingerprint":"fp_ollama"}
		if err := json.Unmarshal(line, &cr); err != nil {
			return Errorf("%s %w", string(line), err)
		}

		// adapt from generate response ("text" => "content")
		if len(cr.Choices) != 0 {
			cr.Message.Role = "assistant"
			cr.Message.Content = cr.Choices[0].Text
			if cr.Choices[0].FinishReason != nil && *cr.Choices[0].FinishReason != "" {
				cr.DoneReason = *cr.Choices[0].FinishReason
			}
			cr.Done = cr.DoneReason != ""
			if !last.Done && cr.Done {
				last = cr
				continue
			}
		}
		if e.Options.Debug > 1 {
			println("line:", string(line))
		}
		// fix usage-after-done
		{
			skip := false
			if cr.Message.Content == "" && cr.Usage != nil {
				skip = true
				last.Usage = cr.Usage
				last.Timings = cr.Timings
				last.Usage.Model = cr.Model
			} else if !cr.Done {
				cr.Usage = nil
			}
			if skip {
				continue
			}
		}
		for _, handler := range handlers {
			if err := handler(cr); err != nil {
				return Errorf("%w", err)
			}
		}
	}
	if last.Done {
		for _, handler := range handlers {
			if err := handler(last); err != nil {
				return Errorf("%w", err)
			}
		}
	}
	return nil
}
