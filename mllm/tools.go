package mllm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"

	"github.com/aerth/mostly/stackerr"
)

// Tool has JSON spec and Exec func
//
// Your toolrunner can parse args and pass to Exec how you want to.
type Tool struct {
	Spec     // Spec is a json.RawMessage, contains name
	Exec any `json:"-"` // Exec func, typically: func(ctx context.Context, args map[string]any) (any, error)
}

// Spec is a Tool Specification. Minimally, {"name": "foo", "description": "foo"}
//
// Typically, something like
//
//	{"name": "foo", "description": "foo", "parameters": {"type": "object", "properties": {"some_argname": {"type": "string"}}}}}
type Spec = json.RawMessage

type Tools []Tool

// callFuncV1,callFuncV1B, callFuncV1C, are completly optional. Any function signature may be used by a custom toolrunner.
type (
	callFuncV1  = func(ctx context.Context, args map[string]any) (output any, err error)
	callFuncV1B = func(ctx context.Context, args json.RawMessage) (output any, err error)
	callFuncV1C = func(ctx context.Context, m Message, index int) (output any, err error)
)

// ToJSON ensures each tool is wrapped in a `"type": "function", "function":` wrapper.
//
// see [Tool.MarshalJSON]
// see [Tools.MarshalJSON]
func (t Tools) ToJSON() []json.Marshaler {
	a := make([]json.Marshaler, len(t))
	for i := range t {
		a[i] = t[i]
	}
	return a
}

func (t Tools) MarshalJSON() ([]byte, error) {
	return json.Marshal([]Tool(t)) // plain now
}

// WrapToolSpec wraps a tool spec in a `"type": "function", "function":` wrapper.

// ByName get a Tool
func (t Tools) ByName(name string) Tool {
	for i := range t {
		if t[i].GetName() == name {
			return t[i]
		}
	}
	return Tool{}
}

type ctxkey string

const (
	ctxkeyCaller    = ctxkey("caller")
	ctxkeyCall      = ctxkey("call")
	ctxkeyCallIndex = ctxkey("call-index")
	ctxkeyClient    = ctxkey("client")
)

func WithCaller(ctx context.Context, caller Message) context.Context {
	return context.WithValue(ctx, ctxkeyCaller, caller)
}

func WithCall[T any](ctx context.Context, call Call[T]) context.Context {
	return context.WithValue(ctx, ctxkeyCall, call)
}

func WithCallIndex(ctx context.Context, index int) context.Context {
	return context.WithValue(ctx, ctxkeyCallIndex, index)
}

func WithClient(ctx context.Context, client E) context.Context {
	return context.WithValue(ctx, ctxkeyClient, client)
}

func CtxCaller(ctx context.Context) (Message, bool) {
	x, ok := ctx.Value(ctxkeyCaller).(Message)
	return x, ok
}

func CtxCallIndex(ctx context.Context) (int, bool) {
	x, ok := ctx.Value(ctxkeyCallIndex).(int)
	return x, ok
}

func CtxCall[T any](ctx context.Context) (Call[T], bool) {
	x, ok := ctx.Value(ctxkeyCall).(Call[T])
	return x, ok
}

func CtxClient(ctx context.Context) (E, bool) {
	x, ok := ctx.Value(ctxkeyClient).(E)
	return x, ok
}

// Run returns the raw tool output, such as `42` or `"foo"` or `{"foo": 42}`
//
// Tool Runner should wrap this in a [ReplyTool] or [ReplyToolOrError]
func (t Tools) Run(ctx context.Context, name string, args any) (output any, err error) {
	tool := t.ByName(name)
	if tool.Spec == nil {
		return nil, Errorf("%w", ErrToolNotFound)
	}
	if tool.Exec == nil { // a non-exec tool should not be handled by Run
		return nil, Errorf("%w", ErrNoExec)
	}
	out, err := tool.Run(ctx, args)
	if err != nil {
		return out, Errorf("%w", err)
	}
	return out, nil
}

var (
	ErrToolNotFound = errors.New("tool not found")
	ErrNoExec       = errors.New("tool has no exec")
)

// Run should be wrapped in a [ReplyTool] or [ReplyToolOrError]
func (t Tool) Run(ctx context.Context, args any) (output any, err error) {
	switch fn := t.Exec.(type) {
	case callFuncV1:
		var m map[string]any
		switch x := args.(type) {
		case map[string]any:
			m = x
		case json.RawMessage:
			m = map[string]any{}
			if err := json.Unmarshal(x, &m); err != nil {
				return nil, stackerr.Errorf("arg not object: %w", err)
			}
		case nil:
			m = nil
		default:
			return nil, stackerr.Errorf("invalid args type %T", args)
		}
		return fn(ctx, m)
	case callFuncV1B:
		var m json.RawMessage
		switch x := args.(type) {
		case map[string]any:
			js, err := json.Marshal(x)
			if err != nil {
				return nil, err
			}
			m = js
		case nil:
			m = nil
		case json.RawMessage:
			m = x
		default:
			return nil, stackerr.Errorf("invalid args type %T", args)
		}
		return fn(ctx, m)
	case callFuncV1C:
		caller, ok := CtxCaller(ctx)
		if !ok {
			return nil, stackerr.Errorf("no caller in ctx")
		}
		index, _ := CtxCallIndex(ctx)
		return fn(ctx, caller, index) // TODO: multiple calls again
	}
	return nil, stackerr.Errorf("no runner for sig %T", t.Exec)
}

// GetName extracts the name for finding the matching tool for a [Call]
//
// Used by [Tools.ByName]
func (t Tool) GetName() string {
	if t.Spec == nil {
		return ""
	}
	var x toolNameWrap
	if err := json.Unmarshal(t.Spec, &x); err != nil {
		Slog().Error("GetName: json decode tool spec failed", "err", err)
		return ""
	}
	name := x.GetName()
	if name == "" {
		println("check tool spec (has no name):", string(t.Spec))
	}
	return name
}

// toolNameWrap finder (wrapped or unwrapped) in `"type":"function"`
// Caller should access [toolNameWrap.GetName] method
//
// Used by [Tool.GetName] and [Tools.ByName]
type toolNameWrap struct {
	Name     string   `json:"name,omitempty"`
	Function struct { // if wrapped
		Name string `json:"name,omitempty"`
	} `json:"function"`
}

// GetName of [Tool] function [Spec] or [Call]
func (n toolNameWrap) GetName() string {
	if n.Function.Name != "" {
		return n.Function.Name
	}
	return n.Name
}

// Call is for a tool-runner to decode arguments.
// Callers may use Call[struct{Path string}] to decode `"arguments": {"path": "foo.txt"}`
//
// It handles the case where Arguments json object is passed as a json string.
//
// See [Call.UnmarshalJSON]
type Call[T any] struct {
	ID       string      `json:"id,omitempty"`
	Index    int         `json:"index"`
	Type     string      `json:"type,omitempty"`
	Function Function[T] `json:"function"`
}
type Function[T any] struct {
	Name      string `json:"name"`
	Arguments T      `json:"arguments,omitempty"`
}

// ToRaw converts back to a js arguments
func (c Call[T]) ToRaw() Call[json.RawMessage] {
	js, err := json.Marshal(c.Function.Arguments)
	if err != nil {
		panic(err.Error())
	}
	return Call[json.RawMessage]{
		Function: Function[json.RawMessage]{
			Name:      c.Function.Name,
			Arguments: js,
		},
		ID:    c.ID,
		Index: c.Index,
		Type:  c.Type,
	}
}

// FromRaw attempts to decode from JSON
func (c *Call[T]) FromRaw(js json.RawMessage) error {
	if len(js) == 0 {
		return nil
	}
	isString := false
	if _, ok := any(c.Function.Arguments).(string); ok {
		isString = true
		//	println("STRING")
		//} else {
		//	println(fmt.Sprintf("%T NOT STRING", c.Function.Arguments))
	}
	if !isString && js[0] != '{' {
		var v string
		if err := json.Unmarshal(js, &v); err != nil {
			return stackerr.Errorf("unwrap stage 1: %w", err)
		}
		js = json.RawMessage(v)
	}
	err := json.Unmarshal(js, &c)
	if err != nil {
		return stackerr.Errorf("FromRaw unmarshal Call[%T]: %+v", c.Function.Arguments, err)
	}
	return nil
}

func (f Function[T]) ToJSON() json.RawMessage {
	b, err := json.Marshal(f)
	if err != nil {
		panic(err.Error())
	}
	return b
}

func (f Function[T]) ArgsToMap() map[string]any {
	if args, ok := any(f.Arguments).(map[string]any); ok {
		return args // return existing args directly
	}
	b, err := json.Marshal(f.Arguments)
	if err != nil {
		panic(err.Error())
	}

	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		panic(err.Error())
	}
	return m
}

func (f Function[T]) ArgsToJSON() json.RawMessage {
	b, err := json.Marshal(f.Arguments)
	if err != nil {
		panic(err.Error())
	}
	return b
}

func (c *Call[T]) ToJSON() json.RawMessage {
	b, err := json.Marshal(c)
	if err != nil {
		panic(err.Error())
	}
	return b
}

func (c *Call[T]) FromPlain(from Call[json.RawMessage]) error {
	c.Function.Name = from.Function.Name
	c.ID = from.ID
	c.Index = from.Index
	if err := json.Unmarshal(from.Function.Arguments, &c.Function.Arguments); err != nil {
		return Errorf("FromPlain: %w", err)
	}
	return nil
}

func WrapToolSpec(js json.RawMessage) ([]byte, error) {
	if len(js) < 5 {
		return nil, nil
	}
	if isWrapped(js) {
		return json.Marshal(js)
	}
	return json.Marshal(map[string]any{"type": "function", "function": js})
}

func (t Tool) MarshalJSON() ([]byte, error) {
	return WrapToolSpec(t.Spec)
}

func isWrapped(rawMessage json.RawMessage) bool {
	return bytes.Contains(rawMessage, []byte(`"function":`))
}

func (c *Call[T]) UnmarshalJSON(b []byte) error {
	type Plain Call[json.RawMessage]
	var rawcall Plain
	err := json.Unmarshal(b, &rawcall)
	if err != nil {
		return stackerr.Errorf("unmarshal plain call: %w", err)
	}
	isString := fmt.Sprintf("%T", c.Function.Arguments) == "string"
	// case: "arguments": "{\"foo\": \"bar\"}"
	if !isString && len(rawcall.Function.Arguments) > 2 && rawcall.Function.Arguments[0] == '"' && rawcall.Function.Arguments[1] == '{' {
		// unquote
		var z string
		err = json.Unmarshal(rawcall.Function.Arguments, &z)
		if err != nil {
			return err
		}
		if len(z) == 0 || z[0] != '{' {
			return stackerr.Errorf("unhandled arguments")
		}
		// now: "arguments": {"foo": "bar"}
		rawcall.Function.Arguments = json.RawMessage(z)
	}
	*c = Call[T]{
		ID:    rawcall.ID,
		Index: rawcall.Index,
		Type:  "function",
	}
	c.Function.Name = rawcall.Function.Name
	// decode args
	// case: "arguments": {"foo": "bar"}
	var args T
	if len(rawcall.Function.Arguments) != 0 {
		err = json.Unmarshal(rawcall.Function.Arguments, &args)
		if err != nil {
			slog.Error(fmt.Sprint(string(debug.Stack())), "val", string(rawcall.Function.Arguments))
			return stackerr.Errorf("unmarshal inner args %T: %w", args, err)
		}
	}
	c.Function.Arguments = args
	return nil
}

// ReplyTool wraps a tool output (usually string) as a proper Message.
//
// see [ReplyTool]
func (c Call[T]) ReplyTool(val any) Message {
	return ReplyTool(c, val)
}

func (c Call[T]) ReplyToolOrError(val any, err error) Message {
	if err != nil {
		return ReplyTool(c, err)
	}
	return ReplyTool(c, val)
}

func ReplyToolOrError[T any](call Call[T], val any, err error) Message {
	if err != nil {
		return ReplyTool(call, err)
	}
	return ReplyTool(call, val)
}

// ToolImageInput is a type that a tool can return for [ReplyTool] to attach images
//
// see ToolOut for a basic implementation
type ToolImageInput interface {
	GetContent() string
	Images() [][]byte
}

// ToolOut implements [ToolImageInput].
type ToolOut struct {
	S string
	I [][]byte
}

// GetContent implements [ToolImageInput].
func (t ToolOut) GetContent() string {
	return t.S
}

// Images implements [ToolImageInput].
func (t ToolOut) Images() [][]byte {
	return t.I
}

var _ ToolImageInput = ToolOut{}

// ReplyTool wraps a tool output (usually string) as a proper Message.
//
// The val is converted to a string, and tool Name and ID is corrected.
// (Without using this function, the LLM might not "see" the tool output Message.)
func ReplyTool[T any](call Call[T], val any) Message {
	toolname := call.Function.Name
	callID := call.ID
	var tooloutContent string
	switch x := val.(type) {
	case nil:
		tooloutContent = ""
	case ToolImageInput:
		return Message{Role: "tool", ToolCallID: callID, ToolName: toolname, Content: x.GetContent(), Images: x.Images()}
	case error: // tool can return err
		tooloutContent = fmt.Sprintf("Tool returned error: %+v", x)
	case string: // the usual case
		tooloutContent = x
	case json.RawMessage:
		tooloutContent = string("```json\n" + string(x) + "\n```") // fenced code block
	case fmt.Stringer:
		tooloutContent = x.String()
	default:
		if js, err := json.Marshal(val); err == nil {
			tooloutContent = string("```json\n" + string(js) + "\n```") // fenced code block
		} else { // TODO: non stringer non marshalable ...
			Slog().Error("encoding tool output failed", "err", err, "typ", fmt.Sprintf("%T", val))
			tooloutContent = fmt.Sprint(val)
		}
	}
	if tooloutContent == "" {
		tooloutContent = "(the tool had no output)"
	}
	return Message{Role: "tool", ToolCallID: callID, ToolName: toolname, Content: tooloutContent}
}

func ToolNames(tools Tools) []string {
	names := make([]string, len(tools))
	for i := range tools {
		names[i] = tools[i].GetName()
	}
	return names
}

func (t Tools) Names() []string {
	return ToolNames(t)
}
