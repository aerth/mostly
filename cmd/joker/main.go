package main

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/aerth/mostly/mllm"
)

func main() {
	log.SetFlags(0)
	historyfile := "history.tmp"
	think := "none"
	mllm.DefaultOptions.Temperature = new(1.3)
	flag.StringVar(&think, "think", think, "think")
	flag.StringVar(&historyfile, "history", historyfile, "history file so jokes do not repeat (jsonl)")
	mllm.Flags()
	flag.Parse()

	if os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "" {
		g := "\x1b[90m"
		r := "\x1b[0m"
		mllm.Defaults.DefaultThinkPre = g
		mllm.Defaults.DefaultThinkPost = r
	}

	thinker := io.Writer(os.Stderr)
	f := os.NewFile(3, "third")
	if f != nil {
		_, err := f.Stat()
		if err == nil {
			thinker = f
		} else {
			_ = f.Close()
		}
	}
	streamer := mllm.NewHandlerOut(os.Stdout,
		thinker, io.Discard,
		os.Stderr, mllm.Defaults.DefaultThinkPre, mllm.Defaults.DefaultThinkPost)
	client := mllm.Default()
	client = mllm.E{
		Host:         client.Host,    // LLM_HOST
		Model:        client.Model,   // LLM_MODEL
		Headers:      client.Headers, // LLM_API_KEY
		Options:      client.Options, // to simplify flags above
		StreamWriter: client.StreamWriter,
		Client:       http.DefaultClient,
		Handlers:     []mllm.StreamHandler{streamer.HandleChat},
	}
	println("host", client.Host.String())
	println("model", client.Model)
	println("think", think)
	system := "You are a joke creator. No markdown, No other output."
	prompt := "Tell funny short story"

	// history file example for non-conversation
	if historyfile != "" {
		history, _ := os.ReadFile(historyfile)
		if len(history) != 0 {
			prompt += "\nDo not repeat previous jokes: " + string(history)
		}
	}
	var resp mllm.ChatResponse
	err := client.Stream(
		context.TODO(),
		mllm.Messages{
			{Role: "system", Content: system},
			{Role: "user", Content: prompt},
		}, think, resp.Handler, streamer)
	if err != nil {
		log.Fatalf("Stream: %+v", err)
	}
	out := resp.Message
	if strings.Contains(out.Content, "Wait, ") ||
		strings.Contains(out.Content, "Actually, ") ||
		strings.Contains(out.Content, "STOP") {
		log.Fatalln("fatal: bad generated")
	}
	if historyfile != "" && historyfile != "none" {
		f, err := os.OpenFile(historyfile, os.O_CREATE|os.O_APPEND|os.O_RDWR, 0o644)
		if err == nil {
			err = json.NewEncoder(f).Encode(out.Content)
		}
		if err != nil {
			slog.Error("history file", "err", err)
		}
	}
}
