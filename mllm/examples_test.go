package mllm_test

import (
	"context"
	"log"
	"os"

	"github.com/aerth/mostly/mllm"
)

func ExampleDefault() {
	// capture the default constructor
	def := mllm.Default
	mllm.Default = func() mllm.Client {
		c := def()
		// modify default
		if c.Model == "" {
			// default uses LLM_MODEL not MODEL
			c.Model = os.Getenv("MODEL")
		}
		return c
	}
	// Output:
	//
}

func ExampleGet() {
	ai := mllm.Default()
	ctx := context.Background()
	think := "none"
	ai.Tools = nil
	_, err := ai.Get(ctx, mllm.Messages{
		{Role: "system", Content: "You are a helpful, concise assistant. You provide clear and direct answers."},
		{Role: "user", Content: "in one word, what is the capital of France?"},
	}, think)
	if err != nil {
		log.Fatalf("%+v", err)
	}
	// Output:
	// Paris
}
