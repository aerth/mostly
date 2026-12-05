package mllm_test

import (
	"testing"

	"github.com/aerth/mostly/mllm"
)

func TestInfo1(t *testing.T) {
	models, err := mllm.Default().ListModels()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range models.IDS() {
		println("model:", v)
	}
}
