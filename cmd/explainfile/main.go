package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	"github.com/aerth/mostly/mllm"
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
	think := "none"
	flag.BoolVar(&mllm.HideToolCalls, "q", mllm.HideToolCalls, "hide tool calls")
	flag.StringVar(&think, "think", think, "think value (none,low,medium,high,xhigh)")
	flag.Parse()

	// must have LLM_HOST LLM_MODEL env
	client := mllm.Default()
	if e := client.ValidateConfig(think); e != nil {
		log.Printf("fatal: %+v", e)
	}
	filename := flag.Arg(0)
	if filename == "" {
		println("filename argument missing")
		os.Exit(1)
	}
	if _, err := os.Stat(filename); err != nil {
		println("fatal:", err.Error())
		os.Exit(1)

	}
	ctx := context.TODO()

	toolbox := mllm.Tools{readfile} // this toolbox has one tool.
	client.Tools = toolbox.ToJSON()
	if false {
		for _, clientTool := range client.Tools {
			js, _ := clientTool.MarshalJSON()
			println("TOOL:", string(js))
		}
	}

	convo := mllm.Messages{
		{Role: "system", Content: "Use the tools to help the user"},
		{Role: "user", Content: "Read and explain the file. No markdown, No fluff. Filename: " + filename},
	}
	detectColorThink() // may modify mllm.DefaultThinkPre and mllm.DefaultThinkPost
	thinker := getThinkOut()
	if os.Getenv("S1") == "" {
		streamer := mllm.NewHandlerOut(os.Stdout,
			thinker, os.Stderr, os.Stderr,
			mllm.DefaultThinkPre, mllm.DefaultThinkPost)
		client.Handlers = append(client.Handlers, streamer)
		//	client.StreamWriter.Writer = nil // os.Stdout
		//	client.StreamWriter.ThinkWriter = nil // os.Stderr
		//	client.StreamWriter.ToolWriter = nil  // os.Stderr
		//	client.StreamWriter.UsageWriter = nil // os.Stderr
	}
	if err := doOrchLoop(ctx, client, convo, think, toolbox); err != nil {
		log.Fatalf("%+v", err)
	}
}

func detectColorThink() {
	if os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "" {
		g := "\x1b[90m"
		r := "\x1b[0"
		mllm.DefaultThinkPre = g
		mllm.DefaultThinkPost = r
	}
}

func getThinkOut() io.Writer {
	// set up colorized thinking (reasoning) stream to fd 3 (if 3> detected)
	thinker := io.Writer(os.Stderr)
	{
		f := os.NewFile(3, "fd-3-think")
		if f != nil {
			_, err := f.Stat()
			if err == nil { // user command line has 3> in it
				thinker = f
			} else {
				_ = f.Close()
			}
		}
	}
	return thinker
}

func doOrchLoop(ctx context.Context, client mllm.E, convo mllm.Messages, think any, toolbox mllm.Tools) error {
	if len(convo) == 0 {
		return fmt.Errorf("example: missing user message")
	}
	if len(client.Handlers) == 0 && client.StreamWriter.Writer == nil {
		return fmt.Errorf("example: must add streamhandler (this loop does not print on its own)")
	}
	caller, err := client.Get(ctx, convo, think)
	if err != nil {
		log.Fatalf("fatal: %+v", err) // error is a stackerr, can trace with %+v
		os.Exit(1)
	}
	convo = append(convo, caller.Message)

	for index, js := range caller.Message.ToolCalls {
		var call mllm.Call[struct {
			Name string `json:"name"`
		}]
		err = json.Unmarshal(js, &call)
		if err != nil {
			return err
		}
		ctx2 := ctx
		// unnecessary in this example but, your tool Exec funcs may use/require "caller" message
		ctx2 = mllm.WithCaller(ctx2, caller.Message)
		ctx2 = mllm.WithCall(ctx2, call)
		ctx2 = mllm.WithCallIndex(ctx2, index)

		// run the tool
		toolout, err := toolbox.Run(ctx2, call.Function.Name, call.Function.ArgsToMap())
		if err != nil {
			println("fatal toolbox", call.Function.Name, err.Error())
			os.Exit(1)
		}
		// add to convo, and importantly: **wrapped correctly!**
		convo = append(convo, call.ReplyTool(toolout))
	}
	_, err = client.Get(ctx, convo, false)
	if err != nil {
		return err
	}
	return nil
}
