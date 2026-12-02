package mllm

import (
	"context"
	"fmt"
)

// Stream with handlers(only) or to [E.Writer], calls [E.Do]
//
// Like all [E] methods, uses stream mode with /v1/chat/completions endpoint.
func (e E) Stream(ctx context.Context, messages []Message, think any, handlers ...StreamHandler) error {
	if len(messages) == 0 {
		return Errorf("%w", ErrNoConvo)
	}
	if e := e.ValidateConfig(think); e != nil {
		return Errorf("%w", e)
	}
	creq := e.NewRequest(messages, think) // uses 'think'
	if creq == nil {
		return Errorf("could not create request")
	}
	if think == nil && creq.Think != nil { // creq think should be same nilness
		return fmt.Errorf("error")
	}
	if e.PreRequest != nil {
		if err := e.PreRequest(creq); err != nil {
			return Errorf("%w", err)
		}
	}
	if e.PostRequest != nil {
		if err := e.PostRequest(creq); err != nil {
			return Errorf("%w", err)
		}
	}
	return Stream(ctx, *creq, e.Do, handlers...)
}

func Stream(ctx context.Context, creq ChatRequest, eDo func(ctx context.Context, creq ChatRequest, handlers []StreamHandler) error, handlers ...StreamHandler) error {
	if err := eDo(ctx, creq, handlers); err != nil {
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
func (e E) GetMessage(ctx context.Context, messages []Message, think any) (Message, error) {
	x, err := e.Get(ctx, messages, think)
	return x.Message, err
}

// Get calls [E.Stream] and waits until finished, returning the full ChatResponse
//
// Uses [E.Stream], writes stream text to [E.Writer] if non-nil, returns full [ChatResponse]
//
// Like all [E] methods, uses stream mode with /v1/chat/completions endpoint.
func (e E) Get(ctx context.Context, messages []Message, think any) (ChatResponse, error) {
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
func (e E) Generate(ctx context.Context, sys string, usr string, think any) (Message, error) {
	if sys == "" {
		sys = "You are a helpful assistant."
	}
	return e.GetMessage(ctx, Messages{
		{Role: "system", Content: sys},
		{Role: "user", Content: usr},
	}, think)
}

// StreamBG uses [E.Stream], closing ch after streaming is finished, sending non-nil error to the channel
//
// *does not add handlers*
func (e E) StreamBG(ctx context.Context, messages []Message, think any, handlers ...StreamHandler) chan error {
	ch := make(chan error)
	go func() {
		err := e.Stream(ctx, messages, think, handlers...)
		ch <- err // may be nil
		close(ch)
	}()
	return ch
}
