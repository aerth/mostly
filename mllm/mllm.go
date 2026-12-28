// Package mllm is simple llm client, part of aerth/mostly project
package mllm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/aerth/mostly/stackerr"
)

type Client = E

// E (Endpoint) holds information for future requests
//
// Writer for streaming output with ThinkPre and ThinkPost.
//
// See [E.Stream]
type E struct {
	// minimally
	Host  url.URL // the LLM API (required)
	Model string  // the model name (required)

	// optional

	Client       *http.Client                                   `json:"-"` // custom http client (optional)
	Headers      map[string]string                              `json:"-"` // custom headers (optional)
	Tools        []json.Marshaler                               // The tool specs to send to LLM API. Bring your own tools (optional)
	Options      *Options                                       // Options (optional) added to each NewRequest
	StreamWriter W1                                             `json:"-" gorm:"-"` // for Get and other funcs that use [E.Get]
	PreRequest   func(id uuid.UUID, request *ChatRequest) error `json:"-"`          // ChatRequest modifier hook (in [E.Stream] before [Stream])
	PostRequest  func(id uuid.UUID, err error) error            `json:"-"`          // Post-Stream func called with err returned from [Stream] in [E.Stream]
	Handlers     []StreamHandler                                `json:"-"`          // Handlers **added** to all requests
	From         string                                         // From for new ChatMessages, used by [E.MultiChat], [E.MultiChat2] for multi-participants
	ThreadID     uuid.UUID                                      // ThreadID used for new ChatMessages, used by [E.MultiChat], [E.MultiChat2] for multi-participants
}

func ToMarshalers(v ...json.Marshaler) []json.Marshaler {
	return v
}

func (t Tools) ToMarshalers() []json.Marshaler {
	return t.ToJSON()
}

func _() {
	println("OK")
	ToMarshalers(json.RawMessage(""))
}

// W1 (writer wrapper v1)
type W1 struct {
	// Writer if non-nil will be automatically added as a stream handler to [[E.Get]]. and if none others, [[E.Stream]]
	Writer, ThinkWriter, ToolWriter, UsageWriter io.Writer `json:"-"`
	ThinkPre                                     string    // optional, default used in [NewEndpoint]
	ThinkPost                                    string    // optional, default used in [NewEndpoint]
}

func (w W1) IsEmpty() bool {
	return w == (W1{})
}

func Noop(cr ChatResponse) error { return nil }
func (w W1) New() StreamHandler {
	return NewHandlerOut(w.Writer, w.ThinkWriter, w.ToolWriter, w.UsageWriter, w.ThinkPre, w.ThinkPost)
}

type (
	StreamHandler func(cr ChatResponse) error
)

func (c StreamHandler) HandleChat(cr ChatResponse) error {
	return c(cr)
}

var (
	ErrNoLines = errors.New("no lines read")
	ErrNoConvo = errors.New(`no messages in conversation, did you mean to call: E.GenerateText(ctx, "") to load a model?`)
)

// Defaults is a global set of configuration options
//
// Example usage:
//
//	defaults := &mllm.Defaults
//	defaults.HideThink = true
//	defaults.HideToolCalls = true
//
// TODO: shrink
var Defaults = struct {
	ThinkPre                string
	ThinkPost               string
	HideThink               bool
	HideToolCalls           bool
	HideUsageStats          bool
	TruncateLogToolOutChars int // 0 = dont print, -1
	DebugLLMRead            bool
	DebugLLM2               bool
	DebugLLM                bool
	Quiet                   bool
	ThinkRequestType        bool   // if think should be wrapped in `{"effort": v}`
	StopAtFirstHandlerError bool   // if frame should stop processing at first error, or send the frame to all handlers
	DefaultModel            string // --model flag
	DefaultHost             string // --host flag
	DefaultHTTPClient       *http.Client
	ForcePath               bool
	ThinkNewline            bool // For [NewHandlerOut]. Should stay false if [DefaultThinkPost] has new line

	// From for ChatMessage
	// (bot name used in MultiChat, MultiChat2)
	From string

	Thread     uuid.UUID // default thread for MultiChat, MultiChat2
	ThreadFlag string

	// KeepAlive used in [E.NewRequest] and [E.GenerateText]
	//
	// Ollama users can set -1
	KeepAlive int // -1
	// Print     StreamHandler // NewHandlerOut(os.Stdout, os.Stderr, os.Stderr, os.Stderr, Defaults.ThinkPre, Defaults.ThinkPost).HandleChat

	// ToolCallFormatter formats a tool call for call log
	//
	// default is json (`{"mllm_tool_call": {...}}`) with a newline suffix
	ToolCallFormatter func(w io.Writer, rawMessage json.RawMessage) (err error)
}{
	ThinkPre:  "Thinking:\n",            // for default printer
	ThinkPost: "\n... done thinking.\n", // for default printer

	ThinkRequestType:        false, // if think should be wrapped in `{"effort": v}`
	StopAtFirstHandlerError: true,  // if frame should stop processing at first error, or send the frame to all handlers
	HideThink:               false, // for default printer [NewHandlerOut]
	HideToolCalls:           false, // for default printer
	HideUsageStats:          false, // for default printer
	TruncateLogToolOutChars: -1,
	DebugLLMRead:            os.Getenv("MLLM_DEBUG_READ") == "1",
	DebugLLM2:               os.Getenv("LLM_DEBUG") == "2" || os.Getenv("MLLM_DEBUG") == "2",
	DebugLLM:                os.Getenv("LLM_DEBUG") == "1" || os.Getenv("MLLM_DEBUG") == "1",
	Quiet:                   false, // quiet the debug
	KeepAlive:               -1,
	ThreadFlag:              "thread", // --thread. use empty to disable
	ToolCallFormatter:       toolWriter,
}

var (
	printer StreamHandler
	Print   = func(cr ChatResponse) error {
		if printer == nil {
			printer = NewHandlerOut(os.Stdout, os.Stderr, os.Stderr, os.Stderr, Defaults.ThinkPre, Defaults.ThinkPost).HandleChat
		}
		return printer(cr)
	}
)

// envs for mllm defaults, order subject to change
var (
	EnvModel = []string{"MLLM_MODEL", "LLM_MODEL", "OLLAMA_MODEL"}
	EnvHost  = []string{"MLLM_HOST", "LLM_HOST", "OLLAMA_HOST"}
	EnvKey   = []string{"MLLM_API_KEY", "LLM_API_KEY", "OLLAMA_API_KEY"}
)

func firstEnv(k []string) string {
	for i := range k {
		s := os.Getenv(k[i])
		if s != "" {
			return s
		}
	}
	return ""
}

// NewEndpoint reads env and returns a new reusable Endpoint
//
// nil options will be replaced with a new copy of [DefaultOptions] which is modified by [Flags] and main.
//
// nil tools are not replaced.
//
// Customize by replacing [Default]
//
// See [E.StreamBG] or [E.Stream] or [E.Get]
func NewEndpoint(options *Options, tools []json.Marshaler) E {
	if options == nil {
		options = new(DefaultOptions)

		// negative temperature to use model default (--temperature -1 overrides default 1.0)
		if options.Temperature != nil && *options.Temperature < 0 {
			options.Temperature = nil
		}
		if Defaults.DebugLLM2 { // dont override param
			options.Debug = 2
		}
	}
	model := firstEnv(EnvModel)
	host := firstEnv(EnvHost)
	var hostURL url.URL
	if host != "" {
		u, _ := url.Parse(host)
		if u != nil {
			hostURL = *u
			if !Defaults.ForcePath && (hostURL.Path == "" || hostURL.Path == "/") {
				hostURL.Path = "/v1/chat/completions"
			}
		} else {
			Slog().Error("parsing url failed, check env: " + EnvHost[0]) // dont print err
		}
	}
	var hdr map[string]string
	k := firstEnv(EnvKey)
	if k != "" {
		hdr = map[string]string{
			"Authorization": "Bearer " + k,
		}
	}
	e := E{
		Host: hostURL, Model: model,
		Client:       Defaults.DefaultHTTPClient,
		Options:      options,
		Tools:        tools,
		StreamWriter: W1{}, // empty streamwriter, no output
		Headers:      hdr,
		Handlers:     nil,
		ThreadID:     Defaults.Thread,
		From:         Defaults.From,
	}
	e.fixup()
	return e
}

func (e E) WithoutTools() E {
	e.Tools = nil
	return e
}

func (e E) WithTools(tools ...json.Marshaler) E {
	if tools == nil || len(tools) == 0 && tools[0] == nil {
		e.Tools = nil
	} else {
		e.Tools = tools
	}
	return e
}

func (e E) AddHandlers(h ...StreamHandler) E {
	e.Handlers = append(slices.Clone(e.Handlers), h...)
	return e
}

func (e E) WithHandlers(h ...StreamHandler) E {
	e.Handlers = h
	return e
}

func (e E) WithOptions(options *Options) E {
	e.Options = options
	return e
}

// thinkThing Value should be one of: nil, or:
// "minimal", "low", "medium", "high", "xhigh", "ultra", "max", or "none"
type thinkThing struct {
	Value any `json:"-"`
}

// MarshalJSON implements [json.Marshaler] for sending request
func (t thinkThing) MarshalJSON() ([]byte, error) {
	tv := t.Value
	if tv == nil {
		return json.Marshal(nil)
	}
	if v, ok := tv.(bool); ok {
		if !v {
			tv = "none"
		} else {
			tv = nil // TODO: usually nil is on.
		}
	} else if _, ok := tv.(string); !ok {
		return nil, stackerr.Errorf("unknown think type %T", t.Value)
	}
	if Defaults.ThinkRequestType {
		return json.Marshal(map[string]any{"effort": tv})
	} else {
		return json.Marshal(tv)
	}
}

// ChatRequest sent to LLM (/v1/chat/completions or compatible)
type ChatRequest struct {
	Model     string           `json:"model,omitempty"`
	Messages  []Message        `json:"messages,omitempty"`
	Stream    bool             `json:"stream"`
	Think     *thinkThing      `json:"reasoning_effort,omitempty"` // ollama endpoint "think" but /v1/chat/completions is "thinking"
	KeepAlive int              `json:"keep_alive,omitempty"`
	Tools     []json.Marshaler `json:"tools,omitempty"`
	*Options  `gorm:"type:jsonb;serializer:json;default:null"`
}

// Options for ChatRequest
type Options struct {
	Seed             int64    `json:"seed,omitempty"`
	Temperature      *float64 `json:"temperature,omitempty"` // 0.0 to 2.0
	NumCtx           int      `json:"num_ctx,omitempty"`
	TopP             *float64 `json:"top_p,omitempty"`             // 0.0 to 1.0
	TopK             *int     `json:"top_k,omitempty"`             // 1 to ???
	FrequencyPenalty *float64 `json:"frequency_penalty,omitempty"` // -2.0 to 2.0
	PresencePenalty  *float64 `json:"presence_penalty,omitempty"`  // -2.0 to 2.0
	//
	Debug         int `json:"-"` // internal, for printing full chatrequest before sending
	StreamOptions any `json:"stream_options,omitempty" gorm:"-"`
}

// ChatResponse streamable has [ChatResponse.Handler]
//
// See [LMessage]
//
// Example:
//
//	var cr mllm.ChatResponse
//	err := <-mllm.Default().StreamBG(ctx, mllm.Messages{{Role: "user", Content: "hi"}}, false, cr.Handler)
//	println("Bot:", cr.Message.Content)
type ChatResponse struct {
	LLMID       string          `json:"id,omitempty" gorm:"-"`
	Model       string          `json:"model"`
	Created     json.RawMessage `json:"created,omitempty"`
	Done        bool            `json:"done"` // for stream
	DoneReason  string          `json:"done_reason,omitempty"`
	DoneReason2 string          `json:"finish_reason,omitempty" gorm:"-"` // INTERNAL do not use
	Message     Message         `json:"message"`                          // for stream, handlers
	Stats       `gorm:"embedded"`
	Choices     []frameChoice `json:"choices,omitempty"` // INTERNAL do not use
	Object      string        `json:"object,omitempty"`
}

type Usage struct {
	PromptTokens        *int `json:"prompt_tokens,omitempty"`
	CompletionTokens    *int `json:"completion_tokens,omitempty"`
	TotalTokens         *int `json:"total_tokens,omitempty"`
	PromptTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"` // is zero
	} `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens,omitempty"`
	} `json:"completion_tokens_details,omitempty"`
	Model string `json:"model,omitempty"` // internal, copied from ChatResponse
}

type frameChoice struct {
	Index        int     `json:"index"`
	FinishReason *string `json:"finish_reason,omitempty"`
	Delta        Message `json:"delta"`          // for chat
	Text         string  `json:"text,omitempty"` // for gen
}

// Stats has [Stats.String]
type Stats struct {
	LoadDuration       time.Duration `json:"load_duration,omitempty" gorm:"-"`
	PromptEvalDuration time.Duration `json:"prompt_eval_duration,omitempty" gorm:"-"`
	EvalDuration       time.Duration `json:"eval_duration,omitempty" gorm:"-"`
	TotalDuration      time.Duration `json:"total_duration,omitempty" gorm:"-"`
	PromptEvalCount    int           `json:"prompt_eval_count,omitempty" gorm:"-"`
	EvalCount          int           `json:"eval_count,omitempty" gorm:"-"`
	Usage              *Usage        `json:"usage,omitempty" gorm:"type:jsonb;serializer:json;default:null;"`
	Timings            *Timings      `json:"timings,omitempty" gorm:"type:jsonb;serializer:json;default:null;"`
}

// Message from [LMessage] has [Message.Add]
type Message struct {
	Role       string            `json:"role,omitempty"`
	Reasoning  string            `json:"thinking,omitempty" gorm:"default:null"`
	ToolCalls  []json.RawMessage `json:"tool_calls,omitempty" gorm:"type:jsonb;serializer:json;default:null;"`
	ToolName   string            `json:"tool_name,omitempty" gorm:"default:null"`
	ToolCallID string            `json:"tool_call_id,omitempty" gorm:"default:null"`
	Content    string            `json:"content"`
	Images     [][]byte          `json:"-" gorm:"-"` // gorm:"serializer:json;type:jsonb;default:null;"`
	message2   `gorm:"-"`
}
type message2 struct {
	// DO NOT USE
	// ToolCalls2  *Call[json.RawMessage] `json:"tool_call,omitempty" gorm:"-"`         // Internal, DO NOT USE
	ToolCallID2      string      `json:"id,omitempty" gorm:"-"`                // Internal, DO NOT USE
	Reasoning2       string      `json:"reasoning,omitempty" gorm:"-"`         // Internal, DO NOT USE
	Reasoning3       string      `json:"reasoning_content,omitempty" gorm:"-"` // Internal, DO NOT USE
	PendingToolCalls stringCalls `json:"-" gorm:"-"`
}

func (m *Message) UnmarshalJSON(b []byte) error {
	{ // default try content as string
		type alias Message
		var al alias
		err := json.Unmarshal(b, &al)
		if err == nil {
			*m = Message(al)
			return nil
		}
	}

	// get content as []map, rare but we need to be able to unmarshal image message
	type alias struct {
		Content    []map[string]any  `json:"content"`
		Role       string            `json:"role,omitempty"`
		Reasoning  string            `json:"thinking,omitempty" gorm:"default:null"`
		ToolCalls  []json.RawMessage `json:"tool_calls,omitempty" gorm:"type:jsonb;serializer:json;default:null;"`
		ToolName   string            `json:"tool_name,omitempty" gorm:"default:null"`
		ToolCallID string            `json:"tool_call_id,omitempty" gorm:"default:null"`
		Images     [][]byte          `json:"-" gorm:"-"` // gorm:"serializer:json;type:jsonb;default:null;"`
		message2   `gorm:"-"`
	}
	var al alias
	err := json.Unmarshal(b, &al)
	if err != nil {
		return err
	}
	content := ""
	for _, v := range al.Content {
		//slog.Info("got keys", "keys", slices.Collect(maps.Keys(v)))
		if v["type"] == "text" {
			content, _ = v["text"].(string)
		}
		if v["type"] == "image_url" {
			b64, ok := v["image_url"].(map[string]any)
			if !ok {
				slog.Warn("v is", "T", fmt.Sprintf("%T", v["image_url"]))
			}
			//slog.Info("got inner keys", "keys", slices.Collect(maps.Keys(b64)))
			if len(b64) != 0 {
				u, ok := b64["url"].(string)
				if !ok {
					slog.Warn("v is", "T", fmt.Sprintf("%T", b64["url"]))
				}
				_, post, ok := strings.Cut(u, "base64,")
				//			println(post)
				if ok {
					b, err := base64.StdEncoding.DecodeString(post)
					if err != nil {
						return Errorf("%w", err)
					}
					al.Images = append(al.Images, b) // TODO more than one
				}
			}
		}
	}
	*m = Message{
		Role:      al.Role,
		Reasoning: al.Reasoning,
		Content:   content,
		Images:    al.Images,
	}
	return nil
}

func (m Message) MarshalJSON() ([]byte, error) {
	type alias Message
	if len(m.Images) == 0 {
		return json.Marshal(alias(m))
	}
	type imagemessage struct {
		Role    string           `json:"role,omitempty"`
		Content []map[string]any `json:"content"`
	}

	m2 := imagemessage{
		Role:    m.Role,
		Content: []map[string]any{{"type": "text", "text": m.Content}},
	}
	for i := range m.Images {
		typ := http.DetectContentType(m.Images[i])
		if typ == "application/octet-stream" {
			return nil, stackerr.Errorf("could not detect image type")
		}
		//slog.Info("image type", "k", typ)
		jb64, err := json.Marshal(m.Images[i])
		if err != nil {
			return nil, err
		}
		jb64 = jb64[1 : len(jb64)-1] // unquote
		m2.Content = append(m2.Content, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": fmt.Sprintf("data:%s;base64,%s", typ, string(jb64))},
		})
	}
	return json.Marshal(m2)
}

type Messages []Message

func (m Messages) Top() Message {
	l := len(m)
	if l == 0 {
		return Message{}
	}
	return m[l-1]
}

func (m Messages) TopN(n int) Messages {
	l := len(m)
	if l == 0 {
		return nil
	}
	if l <= n {
		return m
	}
	return m[l-n:]
}

func (m Messages) TopRole(role string) Message {
	l := len(m)
	if l == 0 {
		return Message{}
	}
	for i := range m {
		if m[l-i].Role == role {
			return m[i]
		}
	}
	return Message{}
}

func (m Messages) WithoutRole(role string) Messages {
	return slices.DeleteFunc(slices.Clone(m), func(v Message) bool {
		return v.Role == role
	})
}

func (m Messages) SplitRole(role string) (with Messages, without Messages) {
	return slices.DeleteFunc(slices.Clone(m), func(v Message) bool {
		return v.Role != role
	}), m.WithoutRole(role)
}

func (m Messages) OnlyRole(role string) Messages {
	return slices.DeleteFunc(slices.Clone(m), func(v Message) bool {
		return v.Role == role
	})
}

// Add fields of m2 with m for gathering streamed chunks
//
// NOTE: this does not modify m, use `*m = m.Add(m2)`
//
// Used in [ChatResponse.Handler]
func (m Message) Add(m2 Message) Message {
	if m2.Role != "" {
		m.Role = m2.Role
	}
	m.Content += m2.Content
	m.Reasoning += m2.Reasoning
	if m2.Reasoning2 != "" {
		panic("oops")
	}
	if len(m2.ToolCalls) != 0 {
		m.ToolCalls = append(m.ToolCalls, m2.ToolCalls...)
	}
	if m2.ToolName != "" {
		m.ToolName = m2.ToolName
	}
	if m2.ToolCallID != "" {
		m.ToolCallID = m2.ToolCallID
	}
	if len(m2.Images) != 0 {
		m.Images = append(m.Images, m2.Images...)
	}
	if len(m2.PendingToolCalls) != 0 {
		m.PendingToolCalls = append(m.PendingToolCalls, m2.PendingToolCalls...) // NOTE: these are stringCalls ([]Call[string])
	}
	return m
}

// IsEmpty DOES NOT check m.Aux -- see also: [Message.IsBlank]
func (m Message) IsEmpty() bool {
	return m.Content == "" && m.Reasoning == "" && m.Role == "" && len(m.ToolCalls) == 0
}

// IsBlank DOES NOT check m.Aux or m.Role -- see also: [Message.IsEmpty]
func (m Message) IsBlank() bool {
	return m.Content == "" && m.Reasoning == "" && len(m.ToolCalls) == 0
}

func (m Message) Equal(m2 Message) bool {
	return m.Content == m2.Content && m.Reasoning == m2.Reasoning && m.Role == m2.Role &&
		m.ToolName == m2.ToolName && m.ToolCallID == m2.ToolCallID &&
		//	slices.EqualFunc(m.ToolCalls, m2.ToolCalls, bytesEqual) &&
		slices.EqualFunc(m.Images, m2.Images, bytesEqual)
}

func bytesEqual[T ~[]byte](a, b T) bool {
	return bytes.Equal(a, b)
}

var envreloaded bool

// NewHandlerOut plain 🍔
// is a stateful closure for printing **a single assistant message**
//
// writers: Output, Thinking, ToolCalls, Usage
func NewHandlerOut(w, tw, to, uo io.Writer, thinkpre string, thinkpost string) StreamHandler {
	if w == nil {
		w = io.Discard
	}
	if tw == nil {
		tw = io.Discard
	}
	if to == nil {
		to = io.Discard
	}
	if uo == nil {
		uo = io.Discard
	}

	hidethink := Defaults.HideThink
	if !hidethink && tw == nil {
		slog.Warn("had to copy tw from w, set mllm.HideThink or add a ThinkWriter to prevent this warning")
		tw = w // TODO: make hidethink true if no ThinkWriter
	}
	hidecalls := Defaults.HideToolCalls || to == nil
	hidestats := Defaults.HideUsageStats || uo == nil
	wroteC := false
	wroteT := false
	_ = wroteT
	inreason := false
	var calls []json.RawMessage // gathers and waits for Done
	return func(cr ChatResponse) error {
		if !envreloaded { // in case of dot-env. TODO: lazy NewHandlerOut for Print,StderrHandler,StdoutHandler etc, remove this
			envreloaded = true
			hidecalls = Defaults.HideToolCalls || to == nil
			hidestats = Defaults.HideUsageStats || uo == nil
		}

		msg := cr.Message
		content := msg.Content
		think := msg.Reasoning
		done := cr.Done
		if think != "" && !hidethink {
			if !inreason {
				inreason = true
				_, _ = fmt.Fprint(tw, thinkpre)
				fflush(tw)
			}
			_, _ = fmt.Fprint(tw, think)
			fflush(tw)
			wroteT = true
		}
		if content != "" {
			if inreason {
				inreason = false
				_, _ = fmt.Fprint(tw, thinkpost)
				if Defaults.ThinkNewline {
					_, _ = fmt.Fprint(tw, "\n")
				}
				fflush(tw)
				wroteT = true
				time.Sleep(time.Millisecond) // fflush tw before write to w
			}
			_, _ = fmt.Fprint(w, content)
			fflush(w)
			wroteC = done && !strings.HasSuffix(content, "\n")

		}
		if !hidecalls && len(cr.Message.ToolCalls) != 0 {
			calls = append(calls, cr.Message.ToolCalls...)
		}
		if done && wroteT && inreason { // maybe toolcall, could be 'cancelled' or other done with no content TODO: check done reason
			_, _ = fmt.Fprint(tw, thinkpost)
			if Defaults.ThinkNewline {
				_, _ = fmt.Fprint(tw, "\n")
			}
			fflush(tw)
			wroteT = true
			inreason = false
		}

		if done && len(calls) != 0 {
			if !hidecalls && len(calls) != 0 && Defaults.ToolCallFormatter != nil && to != nil {
				for i := range calls {
					_ = Defaults.ToolCallFormatter(to, calls[i]) // tool calls have "index" field already
					fflush(to)
				}
			} else if wroteC { // toolwriter will have printed its own newline char
				_, _ = fmt.Fprint(w, "\n")
				fflush(w)
			}
		} else if done && wroteC { // add new line after content
			_, _ = fmt.Fprint(w, "\n")
			fflush(w)
		}
		// usage outside of 'done'. in case, TODO: related to usage-after-done fix
		// TODO: cr.Done should contain cr.Usage not two separate
		if !hidestats && (cr.Usage != nil) {
			_, _ = fmt.Fprint(uo, "\n")
			//			fflush(w)
			_ = json.NewEncoder(uo).Encode(cr.Usage)
			fflush(uo)
		}
		if done {
			// be kind rewind
			calls = nil
			wroteC = false
			wroteT = false
			inreason = false
		}
		return nil
	}
}

func toolWriter(w io.Writer, rawMessage json.RawMessage) (err error) {
	fflush(w)
	err = json.NewEncoder(w).Encode(map[string]any{"mllm_tool_call": rawMessage})
	if err != nil {
		return Errorf("%w", err)
	}
	fflush(w)
	return nil
}

func fflush(w io.Writer) {
	if flusher, ok := w.(interface{ Flush() error }); ok {
		if err := flusher.Flush(); err != nil {
			panic(err.Error())
		}
	}
}

// Handler for [E.StreamBG] and [E.Stream]
//
// # SWAPS
//
// Is a [StreamHandler] to gather [Message]
func (c *ChatResponse) Handler(in ChatResponse) error {
	c.Done = c.Done || in.Done
	if c.DoneReason == "" {
		c.DoneReason = in.DoneReason
	}
	if in.Stats != (Stats{}) {
		c.Stats = in.Stats // TODO: stats update
	}
	if in.Usage != nil {
		c.Usage = in.Usage
		c.Usage.Model = in.Model
	}
	if c.Usage == nil {
		c.Usage = in.Usage
	} else if in.Usage != nil && in.Usage.CompletionTokens != nil {
		c.Usage = in.Usage // TODO: server adds them but, maybe be more precise dont overwrite?
	}
	if in.Model != "" {
		c.Model = in.Model
	}
	if in.Timings != nil {
		c.Timings = in.Timings // llama adds them TODO: sometimes?
	}
	msg := &c.Message
	*msg = msg.Add(in.Message)
	return nil
}

// NewRequest creates a [ChatRequest] adds e.Model, e.Tools, and e.Options
func (e E) NewRequest(messages []Message, think any) *ChatRequest {
	var thunk *thinkThing
	if think != nil {
		thunk = &thinkThing{Value: think}
	}
	reqBody := ChatRequest{
		Model:     e.Model,
		Messages:  messages,
		Stream:    true,
		Think:     thunk,
		KeepAlive: Defaults.KeepAlive,
		Options:   e.Options,
		Tools: slices.DeleteFunc(slices.Clone(e.Tools), func(v json.Marshaler) bool {
			return v == nil
		}),
	}
	return &reqBody
}

// Do sends a [ChatRequest] and streams response in [E.Read]
func (creq ChatRequest) Do(ctx context.Context, e E, handlers ...StreamHandler) error {
	if len(handlers) == 0 && !e.StreamWriter.IsEmpty() {
		handlers = []StreamHandler{e.StreamWriter.New()}
	}
	if len(handlers) == 0 {
		return Errorf("Do: no stream handlers were given")
	}
	bodyBytes, err := json.Marshal(creq)
	if err != nil {
		return Errorf("json encode request: %w", err)
	}
	if creq.Options != nil && creq.Debug > 1 {
		Slog().Info("sending body js", "body", json.RawMessage(bodyBytes), "size", len(bodyBytes))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.Host.String(), bytes.NewReader(bodyBytes))
	if err != nil {
		return Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	for k, v := range e.Headers {
		req.Header.Set(k, v)
	}

	// send it
	client := e.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Errorf("%w", context.Cause(ctx))
		}
		if true {
			// mask error details
			if e := errors.Unwrap(err); e != nil {
				err = e
			}
			if e := errors.Unwrap(err); e != nil {
				err = e
			}
		}
		return Errorf("http request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return Errorf("unexpected status code: %d (%s) %s", resp.StatusCode, resp.Status, string(b))
	}

	var copybuf bytes.Buffer
	reader := bufio.NewReader(io.TeeReader(resp.Body, &copybuf))

	err = e.Read(ctx, reader, handlers...)
	if errors.Is(err, context.Canceled) {
		return Errorf("read cancelled: %w", err)
	}
	if err != nil {
		if !Defaults.Quiet {
			if e.Options == nil || e.Options.Debug < 2 { // request body was already printed
				Slog().Warn("sent request body", "js", json.RawMessage(bodyBytes))
			}
			Slog().Warn("full response body", "js", copybuf.String())
		}
		return Errorf("Read: %w", err)
	}
	return nil
}

type (
	toolCalls[T any] []Call[T]
	stringCalls      []Call[string] // i.e. "arguments": "{"
)

// Combined fragments of tool calls into final calls
// (one per call index, which usually 1) instead of bunch of fragments
//
// Used in [E.Read] to finish a stream
//
// Should remove [Call] from this TODO:
func (c stringCalls) Combined() toolCalls[string] {
	var a stringCalls
	for i := range c {
		if len(a) == 0 || c[i].Index != a[len(a)-1].Index {
			a = append(a, c[i])
		} else {
			a[len(a)-1].Function.Arguments += c[i].Function.Arguments
		}
	}
	return toolCalls[string](a)
}

// ToJSON used in [E.Read] to recombine to unparsed RawMessages
func (c toolCalls[T]) ToJSON() []json.RawMessage {
	if len(c) == 0 {
		return nil
	}
	a := make([]json.RawMessage, len(c))
	for i := range c {
		a[i] = c[i].ToJSON()
	}
	return a
}

type minireader struct {
	nlines      int
	errors      []error
	modeP1      bool
	callsparsed stringCalls
	Stats       Stats
	Done        bool
}

func (m minireader) NLines() int {
	return m.nlines
}

func (m minireader) Err() error {
	return errors.Join(m.errors...)
}

// ReadStreamFrame reads a line (`data: {}`) into m minireader
//
// If chunkptr is nil, no usage/Done swap happens.
// If chunkptr is given, Usage and Done chunk are not handled, and are instead copied to chunkPtr.
// After receiving Done chunk, chunkPtr should be nil for final line(s)
func (m *minireader) ReadStreamFrame(line []byte, handlers []StreamHandler, chunkPtr *ChatResponse) error {
	m.nlines++
	trimmedLine := bytes.TrimSpace(line)
	if len(trimmedLine) == 0 {
		return nil
	}
	if len(trimmedLine) == 1 && trimmedLine[0] == ':' {
		return nil
	}
	if post, ok := bytes.CutPrefix(trimmedLine, []byte("data: ")); ok {
		trimmedLine = bytes.TrimSpace(post)
		m.modeP1 = true
	}
	if len(trimmedLine) == 0 {
		return nil
	}
	if Defaults.DebugLLMRead {
		Slog().Debug("mllm.ReadStreamFrame", "trimmed", string(trimmedLine))
	}
	if post, ok := bytes.CutPrefix(trimmedLine, []byte("[DONE]")); ok {
		trimmedLine = bytes.TrimSpace(post)
	}
	if len(trimmedLine) == 0 {
		return nil
	}
	if trimmedLine[0] != '{' {
		return ErrorWithResponse{
			error: stackerr.Errorf("not a JSON object"),
			body:  trimmedLine,
		}
	}
	//	println("GOT LINE", len(trimmedLine), string(trimmedLine))
	//
	var chunk ChatResponse
	if err := json.Unmarshal(trimmedLine, &chunk); err != nil { // chunk
		Slog().Error("could not decode JSON stream chunk", "err", err, "chunk", string(trimmedLine))
		return ErrorWithResponse{
			error: stackerr.Errorf("Read: %w", err),
			body:  trimmedLine,
		}
	}
	// various migrations, TODO: remove some unused after confirming all providers
	{
		if chunk.DoneReason2 != "" {
			chunk.Done = true
			chunk.DoneReason = chunk.DoneReason2
			chunk.DoneReason2 = ""
		}
		if chunk.Message.Reasoning2 != "" {
			chunk.Message.Reasoning = chunk.Message.Reasoning2
			chunk.Message.Reasoning2 = ""
			chunk.Message.ToolCallID2 = ""
		}
		if l := len(chunk.Choices); l != 1 {
			if l > 1 || chunk.Usage == nil {
				slog.Warn("found choices", "n", l, "trimmed", json.RawMessage(trimmedLine))
			}
		}
		for i := range chunk.Choices { // usually one
			choice := &chunk.Choices[i]
			if l := len(choice.Delta.ToolCalls); l != 0 {
				if callsfound, err := chunkCollectCall(choice); err != nil {
					return Errorf("Read.chunkCollectCall: %w", err)
				} else if len(callsfound) != 0 {
					m.callsparsed = append(m.callsparsed, callsfound...)
					chunk.Message.PendingToolCalls = callsfound // for UI
					chunk.Message.ToolCalls = nil               // yank from chunk/choice so StreamHandlers dont read partial tools
					choice.Delta.ToolCalls = nil
				}
			}
			if chunk.DoneReason2 != "" {
				chunk.Done = true
				chunk.DoneReason = chunk.DoneReason2
				chunk.DoneReason2 = ""
			}
			if choice.Delta.Reasoning3 != "" {
				choice.Delta.Reasoning = choice.Delta.Reasoning3
			} else if choice.Delta.Reasoning2 != "" {
				choice.Delta.Reasoning = choice.Delta.Reasoning2
			}

			choice.Delta.Reasoning2 = ""
			if ptr := choice.FinishReason; ptr != nil {
				chunk.Done = true
				chunk.DoneReason = *ptr
			}
			if x := chunk.Message.ToolCallID2; x != "" {
				panic("oops")
			}
			chunk.Message = chunk.Message.Add(choice.Delta) // add Delta to chunk.Message
		}
		chunk.Choices = nil
	}
	// keep emptiness if empty
	if !chunk.Done && chunk.Usage == nil && len(m.callsparsed) == 0 && chunk.Message.IsEmpty() {
		Slog().Warn("empty message streamed, possible decode issue", "raw", json.RawMessage(trimmedLine))
	} else if !chunk.Message.IsEmpty() && chunk.Message.Role == "" {
		chunk.Message.Role = "assistant"
	}
	if chunk.Done && len(m.callsparsed) != 0 {
		// send tool calls in the last frame
		chunk.Message.ToolCalls = m.callsparsed.Combined().ToJSON()
		m.callsparsed = nil
		chunk.Message.PendingToolCalls = nil
	}

	if chunk.Usage != nil || chunk.Timings != nil {
		m.Stats = NewStats(chunk.Usage, chunk.Timings) // collect stats. cr.Done was previous frame
	}

	// slog.Info("last", "chunk", chunk, "hasptr", chunkPtr != nil)
	// to fix usage-after-done api issue, send to handlers at the end (usage-with-done)
	if chunkPtr != nil {
		if chunkPtr.Done {
			chunkPtr.Stats = m.Stats // assign stats to ptr
		} else {
			m.Done = chunk.Done || m.Done
			if m.Done {
				chunk.Done = true
				chunk.Stats = m.Stats
			}
			*chunkPtr = chunk // replace with new Done
		}
		if chunk.Done || chunkPtr.Done {
			return nil // handled by caller
		}
	}
	// slog.Info("sending", "chunk", chunk)
	// each of the StreamHandlers (such as [ChatResponse.Handler] )
	return runHandlers(chunk, handlers...)
}

func runHandlers(chunk ChatResponse, handlers ...StreamHandler) error {
	var errs error
	for i, handler := range handlers {
		if err := handler(chunk); err != nil {
			if Defaults.StopAtFirstHandlerError {
				return Errorf("%w", err)
			}
			errs = errors.Join(errs, Errorf("handler %d/%d: %w", i+1, len(handlers), err))
		}
	}
	return errs
}

// Read a stream, collecting for StreamHandlers, stopping immediately at first error.
//
// Nothing is printed, only error is returned. At least one StreamHandler must be given.
//
// NOTE: To modify Read so that, after an error, **all** stream handlers are
// given each frame, caller should set [StopAtFirstHandlerError] to false,
func (e E) Read(ctx context.Context, reader *bufio.Reader, handlers ...StreamHandler) error {
	if len(handlers) == 0 {
		return Errorf("Read: no handlers")
	}
	var mini minireader
	var latestDoneChunk ChatResponse
	for {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		line, err := reader.ReadBytes('\n')
		isEOF := errors.Is(err, io.EOF)
		if isEOF && mini.nlines == 0 {
			slog.Warn("isEOF")
			err = nil
		}
		if isEOF && len(line) == 0 {
			break
		}
		if err != nil {
			return Errorf("ReadStream: %q: %w", e.Host.Host, err)
		}

		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}

		//	if bytes.Equal(line, []byte("data: [DONE]")) {
		//		slog.Info("stream finished", "got", latestDoneChunk)
		//	}
		// to make usage-with-done instead of usage-after-done
		var latestChunkptr *ChatResponse
		if !latestDoneChunk.Done {
			var latestChunk ChatResponse
			latestChunkptr = &latestChunk // wait for Done
		} else {
			latestChunkptr = &latestDoneChunk // gather stats into the done cr
		}
		if err := mini.ReadStreamFrame(line, handlers, latestChunkptr); err != nil {
			return Errorf("ReadStreamFrame %q: %w", e.Host.Host, err)
		}
		//	slog.Info("handled frame", "frame", latestChunkptr, "txt", string(line))
		if latestChunkptr != nil && latestChunkptr.Done && latestChunkptr.Usage == nil { // this will be last sent
			latestDoneChunk = *latestChunkptr
		}
	} // stream loop done

	// if Done was found and should be handled
	if latestDoneChunk.Done {
		if err := runHandlers(latestDoneChunk, handlers...); err != nil {
			return Errorf("%w", err)
		}
	}
	errs := mini.Err()
	lines := mini.NLines()
	if errs != nil {
		return Errorf("%w", errs)
	}
	if lines == 0 {
		return Errorf("%w", ErrNoLines)
	}
	return nil
}

func chunkCollectCall(choice *frameChoice) ([]Call[string], error) {
	var a []Call[string]
	for i := range choice.Delta.ToolCalls {
		var x Call[string]
		if err := json.Unmarshal(choice.Delta.ToolCalls[i], &x); err != nil {
			return nil, err
		}
		a = append(a, x)
	}
	return a, nil
}

func (e E) ValidateConfig(think any) error {
	var errs error
	if e.Model == "" {
		errs = errors.Join(errs, stackerr.Errorf("missing LLM_MODEL"))
	}
	if e.Host.Scheme == "" || e.Host.Host == "" {
		errs = errors.Join(errs, stackerr.Errorf("missing LLM_HOST"))
	}
	_, thinkB := think.(bool)
	_, thinkS := think.(string)
	if !thinkB && !thinkS && think != nil {
		errs = errors.Join(errs, Errorf("weird think type: %T", think))
	}
	if errs != nil {
		return Errorf("%w", errs)
	}
	return errs
}

// Summary in well-known format
func (st Stats) Summary(w io.Writer) error {
	if err := doSummary(w, st); err != nil {
		return Errorf("write summary: %w", err)
	}
	return nil
}

// SummaryString collects [ChatResponse.Stats] into a string
func (c ChatResponse) SummaryString() string {
	return c.Stats.SummaryString()
}

// SummaryString collects [ChatResponse.Stats] into a string
func (st Stats) SummaryString() string {
	var buf bytes.Buffer
	_ = doSummary(&buf, st)
	return buf.String()
}

func NewStats(u *Usage, ti *Timings) Stats {
	pt := 0
	if u != nil && u.PromptTokens != nil {
		pt = *u.PromptTokens
	}
	ec := 0
	if u != nil && u.CompletionTokens != nil {
		ec = *u.CompletionTokens
	}

	gti := ti
	if ti == nil {
		gti = new(Timings)
	}
	return Stats{
		Usage:              u,
		Timings:            ti,
		TotalDuration:      time.Duration((gti.PromptMs + gti.PredictedMs) * float64(time.Millisecond)),
		PromptEvalDuration: time.Duration(gti.PromptMs * float64(time.Millisecond)),
		EvalDuration:       time.Duration(gti.PredictedMs * float64(time.Millisecond)),
		PromptEvalCount:    pt,
		EvalCount:          ec,
	}
}

// doSummary in well-known format
func doSummary(w io.Writer, st Stats) (err error) {
	st = NewStats(st.Usage, st.Timings) // TODO: remove
	if st.TotalDuration != 0 {
		_, err = fmt.Fprintf(w, "total duration:       %v\n", st.TotalDuration)
		if err != nil {
			return Errorf("%w", err)
		}
	}
	if st.LoadDuration != 0 {
		_, err = fmt.Fprintf(w, "load duration:        %v\n", st.LoadDuration)
		if err != nil {
			return Errorf("%w", err)
		}
	}
	usage := st.Usage
	if usage.PromptTokens != nil {
		st.PromptEvalCount = *usage.PromptTokens
	}
	if st.PromptEvalCount != 0 {
		_, err = fmt.Fprintf(w, "prompt eval count:    %d token(s)\n", st.PromptEvalCount)
		if err != nil {
			return Errorf("%w", err)
		}
	}
	if st.PromptEvalDuration != 0 {
		_, err = fmt.Fprintf(w, "prompt eval duration: %s\n", st.PromptEvalDuration)
		if err != nil {
			return Errorf("%w", err)
		}
	}
	if st.PromptEvalCount != 0 && st.PromptEvalDuration != 0 {
		_, err = fmt.Fprintf(w, "prompt eval rate:     %.2f tokens/s\n", float64(st.PromptEvalCount)/st.PromptEvalDuration.Seconds())
		if err != nil {
			return Errorf("%w", err)
		}
	}
	if usage.CompletionTokens != nil {
		st.EvalCount = *usage.CompletionTokens
	}
	if st.EvalCount != 0 {
		_, err = fmt.Fprintf(w, "eval count:           %d token(s)\n", st.EvalCount)
		if err != nil {
			return Errorf("%w", err)
		}
	}
	if st.EvalDuration != 0 {
		_, err = fmt.Fprintf(w, "eval duration:        %s\n", st.EvalDuration)
		if err != nil {
			return Errorf("%w", err)
		}
		_, err = fmt.Fprintf(w, "eval rate:            %.2f tokens/s\n", float64(st.EvalCount)/st.EvalDuration.Seconds())
		if err != nil {
			return Errorf("%w", err)
		}
	}
	return nil
}
