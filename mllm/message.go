package mllm

type lMessage struct {
	Choices           []lChoices `json:"choices"`
	Created           int        `json:"created"`
	ID                string     `json:"id"`
	Model             string     `json:"model"`
	SystemFingerprint string     `json:"system_fingerprint"`
	Object            string     `json:"object"`
	Timings           lTimings   `json:"timings"`
}

var _ = lMessage{} // TODO: remove

type (
	lDelta   struct{}
	lChoices struct {
		FinishReason string `json:"finish_reason"`
		Index        int    `json:"index"`
		Delta        lDelta `json:"delta"`
	}
)

type (
	Timings  = lTimings
	lTimings struct {
		CacheN              int     `json:"cache_n"`
		PromptN             int     `json:"prompt_n"`
		PromptMs            float64 `json:"prompt_ms"`
		PromptPerTokenMs    float64 `json:"prompt_per_token_ms"`
		PromptPerSecond     float64 `json:"prompt_per_second"`
		PredictedN          int     `json:"predicted_n"`
		PredictedMs         float64 `json:"predicted_ms"`
		PredictedPerTokenMs float64 `json:"predicted_per_token_ms"`
		PredictedPerSecond  float64 `json:"predicted_per_second"`
	}
)
