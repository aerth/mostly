package mllm

import (
	"crypto/sha256"
	"flag"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"uuid"

	"github.com/aerth/mostly/stackerr"
)

/* PER-APPLICATION CONFIG */

// TODO: decrease this!

// ThreadHasher for easy thread UUID by "name"
//
// Set to 'nil' if the "--thread" flag should strictly parse UUID.
var ThreadHasher = func(v string) uuid.UUID {
	h := sha256.New()
	_, err := h.Write([]byte(v))
	if err != nil {
		panic(err.Error())
	}
	b := h.Sum(nil)
	var id uuid.UUID
	copy(id[:], b)
	return id
}

var NoLogFlags bool // NoLogFlags can be set to true to disable -v and -q flags

var DefaultOptions = Options{
	Temperature:   new(1.0),
	Seed:          -1,
	StreamOptions: map[string]any{"include_usage": true},
}
var _ = Defaults

// ToolCallFormatter formats a tool call for call log
//
// default is json (`{"mllm_tool_call": {...}}`) with a newline suffix
var (
	ToolCallFormatter = toolWriter
)

// Default creates a new reusable LLM client (from env) using [NewEndpoint] with DefaultOptions and no tools.
//
// not to be confused with [Defaults]
var Default = func() E {
	e := NewEndpoint(nil, nil)
	return e
}

var (
	Errorf = stackerr.Errorf
	Slog   = slog.Default
)

// EmbedOptions application-wide global options
//
// Apart from Path, all serve as fallback if not present in request/env.
//
// see [EmbedRequest]
var EmbedOptions = struct {
	EmbedRequest
	URL     url.URL           // OPTIONAL: pick URL or Path  not both
	EnvHost string            // OPTIONAL: the ENV_VAR to check to override [E.Host] (for when using 2 different hosts for llm,embeddings.)
	Path    string            // OPTIONAL: custom endpoint url path (default /api/embed), pick URL or Path not both
	Headers map[string]string // OPTIONAL: if different than LLM_API_KEY, non-nil replaces E.Headers
}{
	Model:   "nomic-embed-text:v1.5",
	EnvHost: "LLM_EMBED_HOST",
	Path:    "/v1/embeddings", // Path is to use same as [E.Host] but different path. NOT used if URL is set
}

// ThreadFlag (flag name) can be renamed if collision with other flag name in your app.
// If empty, it will not be used in [Flags]
//
// Default is "thread" which creates flag --thread <uuid>
//
// Some likely options are "convo" or "thread-id".
var ThreadFlag = "thread"

var threadFlagFn = func(s string) error {
	var id uuid.UUID
	if err := id.UnmarshalText([]byte(s)); err != nil {
		if ThreadHasher == nil {
			return err
		}
		id = ThreadHasher(s)
	}
	Defaults.Thread = id
	return nil
}

// FlagsBasic are more unlikely to collide with other flags than [Flags]
func FlagsBasic() {
	flag.IntVar(&DefaultOptions.NumCtx, "llm-ctx", DefaultOptions.NumCtx, "llm num_ctx (0 does not send to api)")
	flag.IntVar(&Defaults.KeepAlive, "keep-alive", Defaults.KeepAlive, "keep-alive (default 0 does not send to api, use -1 for infinite)")
	flag.Int64Var(&DefaultOptions.Seed, "llm-seed", DefaultOptions.Seed, "llm seed if necessary (0 does not send to api. omitted or -1 is likely 'random')")
	flag.Float64Var(DefaultOptions.Temperature, "temperature", *DefaultOptions.Temperature, "temperature, negative will use model default")
	flag.StringVar(&Defaults.DefaultModel, "model", Defaults.DefaultModel, "model (ONLY if no env var)")
	flag.StringVar(&Defaults.DefaultHost, "host", Defaults.DefaultHost, "host URL (ONLY if no env var)")
}

// Flags useful for programs to use, but not necessary. If -v or -q are already flags, set [NoLogFlags] to true.
func Flags() {
	FlagsBasic()
	if ThreadFlag != "" {
		flag.Func(ThreadFlag, "conversation thread ID (if applicable)", threadFlagFn)
	}
	if !NoLogFlags {
		logFlags()
	}
}

func logFlags() {
	flag.BoolFunc("v", "enable log", func(s string) error {
		if s != "" {
			x, _ := strconv.ParseBool(s)
			if !x {
				return nil
			}
		}
		sl := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
			Level: slog.LevelDebug,
		}))
		Slog = func() *slog.Logger {
			return sl
		}
		return nil
	})
	flag.BoolFunc("q", "less logging", func(s string) error {
		if s != "" {
			x, _ := strconv.ParseBool(s)
			if !x {
				return nil
			}
		}
		sl := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
			Level: slog.LevelWarn,
		}))
		Slog = func() *slog.Logger {
			return sl
		}
		return nil
	})
}
