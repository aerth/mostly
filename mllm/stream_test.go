package mllm_test

import (
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/aerth/mostly/mllm"
	"github.com/aerth/mostly/ncode"
)

// test [mllm.E.Get]
func TestStream4(t *testing.T) {
	ai := mllm.Default()
	if ai.ValidateConfig(false) != nil {
		t.SkipNow()
		return
	}
	mllm.Defaults.KeepAlive = 0
	ai.Options.StreamOptions = map[string]any{"include_usage": true}
	ctx := t.Context()
	got, err := ai.Get(ctx, mllm.Messages{
		{Role: "user", Content: testQuickPrompt},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Usage == nil {
		t.Fatal("wanted usage got nil")
	}
	fmt.Printf("Usage: %s\nModel: %s\n", ncode.JSONString(got.Usage), got.Model)
	fmt.Printf("Timings: %s\n", ncode.JSONString(got.Timings))

	want := []string{
		"total duration:",
		"prompt eval count:",
		"prompt eval duration:",
		"prompt eval rate:",
		"eval count:",
		"eval duration:",
		"eval rate:",
	}
	if got.Timings == nil {
		slog.Warn("TEST: timings were missing. some api dont give timings..")
		want = []string{"prompt eval count:", "eval count:"}
	}
	statsline := got.Stats.SummaryString()
	println(statsline)
	for _, word := range want {
		if !strings.Contains(statsline, word) {
			t.Fatalf("expected %q did not find", word)
		}
	}
}

func TestStreamUsageAfterDone(t *testing.T) {
	ai := mllm.Default()
	if ai.ValidateConfig(false) != nil {
		t.SkipNow()
		return
	}
	var isDone bool
	var hasStats bool

	// test [mllm.E.Read]
	handler := func(cr mllm.ChatResponse) error {
		if !cr.Done && !isDone && !hasStats && cr.Stats == (mllm.Stats{}) {
			return nil
		}
		slog.Info("cr received (should be done:true with non-nil usage)", "cr", cr)
		if !cr.Done && cr.Stats != (mllm.Stats{}) {
			t.Fatalf("expected done-with-usage: was_done=%v got stats=%s", isDone, ncode.JSONString(cr.Stats))
		}
		//if cr.Done || cr.Stats != (mllm.Stats{}) {
		//	slog.Info("int", "cr", cr)
		//}
		if cr.Done {
			isDone = true
		}
		if cr.Stats != (mllm.Stats{}) {
			hasStats = true
		}
		if cr.Done && cr.Stats == (mllm.Stats{}) {
			t.Fatalf("got done without stats, had_prev=%v", hasStats)
		}
		return nil
	}
	ctx := t.Context()
	err := ai.Stream(ctx, mllm.Messages{
		{Role: "user", Content: testQuickPrompt},
	}, false, handler)
	if err != nil {
		t.Fatal(err)
	}
}

func TestStream6(t *testing.T) {
	ai := mllm.Default()
	ctx := t.Context()
	handler := mllm.Print
	err := ai.Stream(ctx, mllm.Messages{
		{Role: "user", Content: testQuickPrompt},
	}, false, handler)
	if err != nil {
		println(err.Error())
	}
}

const testQuickPrompt = "Say hello in a few different languages"
