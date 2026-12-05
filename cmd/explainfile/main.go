package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/aerth/mostly/mllm"
	"github.com/aerth/mostly/stackerr"
)

// readfile is an mllm.Tool. It has a Spec and Exec.
var readfile = mllm.Tool{
	Spec: json.RawMessage(`{
  "name": "readfile",
  "description": "reads the content of a file from the filesystem",
  "parameters": {
    "type": "object",
    "properties": {
      "name": {
        "type": "string",
        "description": "the name or path of the file to read"
      }
    },
    "required": [
      "name"
    ]
  }
}`),
	Exec: func(ctx context.Context, args map[string]any) (any, error) {
		name, ok := args["name"].(string)
		if !ok || name == "" {
			return nil, fmt.Errorf("tool call forgot 'name' to readfile (got %v)", args)
		}
		got, err := os.ReadFile(name)
		if err != nil {
			return nil, fmt.Errorf("ReadFile: %w", err)
		}
		// TODO: check if text... use char limit or paging etc
		return fmt.Sprintf("Contents of %q (%d bytes):\n%s", filepath.Base(name), len(got), string(got)), nil
	},
}

func main() {
	log.SetFlags(0)
	// example: set up colorized thinking (reasoning)
	detectColorThink() // may modify mllm.DefaultThinkPre and mllm.DefaultThinkPost
	think := "none"
	flag.BoolVar(&mllm.Defaults.HideToolCalls, "q", mllm.Defaults.HideToolCalls, "hide tool calls")
	flag.StringVar(&think, "think", think, "think value (none,low,medium,high,xhigh)")
	flag.Parse()
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
		AddSource: true,
	})))
	slog.SetLogLoggerLevel(slog.LevelWarn)

	// must have LLM_HOST LLM_MODEL env
	client := mllm.Default()

	// client has no default writer
	if !client.StreamWriter.IsEmpty() {
		panic("had streamwriter")
	}

	if err := client.ValidateConfig(think); err != nil {
		fmt.Fprintf(os.Stderr, "Fatal: %+v\n", stackerr.Errorf("%w", err)) // to stdout in case 2>/dev/null
		os.Exit(1)
	}

	// example: check file exists first
	filename := flag.Arg(0)
	if filename == "" {
		println("Fatal: filename argument missing.\nexample:\n  explainfile README.md\nor, a more complex example:\n  x=$(bin/explainfile -think low README.md 3>&2 4> >(jq -c >&2) | tee /dev/tty)")
		println("optionally,\n\tfd 3 may be used for 'think' stream\n\tfd 4 may be used to record json tool calls\n\tfd 5 may be used for json usage stats\notherwise they all go to stderr")
		os.Exit(1)
	}
	if _, err := os.Stat(filename); err != nil {
		println("file does not exist:", err.Error())
		os.Exit(1)

	}

	// add tools to client for sending spec to LLM API.
	toolbox := mllm.Tools{readfile} // this toolbox has one tool.
	client.Tools = toolbox.ToJSON()

	// create a conversation
	convo := mllm.Messages{
		{Role: "system", Content: "Use the tools to help the user"},
		{Role: "user", Content: "Read and explain the file. No markdown, No fluff. Filename: " + filename},
	}

	// stream to fd 3 (if 3> detected)
	thinker := getThinkOut() // os.Stderr or fd 3

	// example: ..and tool calls (json) to fd 4 (if 4> detected)
	to := getToolCallOut() // os.Stderr or fd 4
	uo := getUsageOut()    // os.Stderr or fd 5

	// NEW: set up a StreamHandler to print out (no default anymore)
	streamer := mllm.NewHandlerOut(os.Stdout, thinker, to, uo,
		mllm.Defaults.DefaultThinkPre, mllm.Defaults.DefaultThinkPost)
	client.Handlers = append(client.Handlers, streamer)

	ctx := context.TODO()
	if err := doOrchLoop(ctx, client, convo, think, toolbox); err != nil {
		fmt.Fprintf(os.Stderr, "Fatal: %+v\n", err) // to stdout in case 2>/dev/null
		os.Exit(1)
	}
}

// doOrchLoop orchestrates tool calls. for a more robust loop, see [orchard](https://github.com/aerth/orchard).
func doOrchLoop(ctx context.Context, client mllm.E, convo mllm.Messages, think any, toolbox mllm.Tools) error {
	if len(convo) == 0 {
		return stackerr.Errorf("example: missing user message")
	}
	if len(client.Handlers) == 0 && client.StreamWriter.Writer == nil {
		return stackerr.Errorf("example: must add streamhandler (this loop does not print on its own)")
	}
	if role := convo.Top().Role; role != "user" && role != "system" {
		return stackerr.Errorf("example: convo should have a 'user' message on top")
	}
	for ctx.Err() == nil {
		// Get new message (blocks)
		caller, err := client.Get(ctx, convo, think)
		if err != nil {
			return stackerr.Errorf("Get: %w", err)
		}
		if len(caller.Message.ToolCalls) == 0 {
			break // loop ends when llm outputs a message with no tool calls
		}
		convo = append(convo, caller.Message)
		for index, js := range caller.Message.ToolCalls {
			// parse the raw json call
			var call mllm.Call[map[string]any]
			err = json.Unmarshal(js, &call)
			if err != nil {
				return stackerr.Errorf("json: %w", err)
			}
			// an [mllm.Call] has name, parsed arguments:
			_ = call.Function.Name
			_ = call.Function.Arguments

			// unnecessary in this example but,
			// your tool Exec funcs may use/require "caller" message, (or even the client mllm.E)
			ctx2 := ctx
			ctx2 = mllm.WithCaller(ctx2, caller.Message)
			ctx2 = mllm.WithCall(ctx2, call)
			ctx2 = mllm.WithCallIndex(ctx2, index)
			ctx2 = mllm.WithClient(ctx2, client) // allows tools to borrow this client ([mllm.E]) with Handlers for recursive tools

			// here is one way of running the tool
			toolout, err := toolbox.Run(ctx2, call.Function.Name, call.Function.ArgsToMap())
			if err != nil {
				return stackerr.Errorf("toolbox.Run(%q): %w", call.Function.Name, err)
			}
			// add to convo, and importantly: **wrapped correctly!**
			convo = append(convo, call.ReplyTool(toolout))
			// example ui feedback
			slog.Debug("tool output", "size", len(convo.Top().Content))
		}
	}
	return nil
}

// some cool funcs

func detectColorThink() {
	if os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "" {
		g := "\x1b[90m"
		r := "\x1b[0m"
		mllm.Defaults.DefaultThinkPre = g
		mllm.Defaults.DefaultThinkPost = r
		mllm.Defaults.ThinkNewline = true
	}
}

func getUsageOut() io.Writer {
	return tryFd(5, "fd-5-usage", os.Stderr)
}

func getToolCallOut() io.Writer {
	return tryFd(4, "fd-4-toolcalls", os.Stderr)
}

func getThinkOut() io.Writer {
	return tryFd(3, "fd-3-think", os.Stderr)
}

func tryFd(fd int, name string, fallbackWriter io.Writer) io.Writer {
	f := os.NewFile(uintptr(fd), name)
	if f != nil {
		if _, err := f.Stat(); err == nil { // user command line has 3> in it
			//slog.Info("opened stream", "fd", fd, "name", name)
			return f
		}
		_ = f.Close()
	}
	return fallbackWriter
}
