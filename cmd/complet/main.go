package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"log/slog"
	"os"

	"github.com/aerth/mostly/mllm"
)

func main() {
	mllm.Flags()
	loadonly := false
	flag.BoolVar(&loadonly, "load", false,
		"load model only, do not read stdin")
	flag.Parse()
	slog.SetDefault(mllm.Slog())
	var (
		e   = mllm.Default()
		in  []byte
		err error
	)
	if !mllm.Defaults.HideThink {
		println("model=", e.Model)
		println("host=", e.Host.Host)
		slog.Debug("hello")
	}
	if !loadonly {
		in, err = io.ReadAll(os.Stdin)
		if err != nil {
			println(err.Error())
			os.Exit(1)
		}
		in = bytes.TrimSpace(in)
	}
	if err := e.ValidateConfig(nil); err != nil {
		println(err.Error())
		os.Exit(1)
	}
	h := mllm.NewHandlerOut(os.Stdout, io.Discard,
		nil, nil, "", "")
	ctx := context.TODO()
	err = e.GenerateText(ctx, string(in), h)
	if err != nil {
		println(err.Error())
		os.Exit(1)
	}
}
