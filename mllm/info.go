package mllm

import (
	"encoding/json"
	"io"
	"net/http"
)

func (e E) ListModels() (InfoDatas, error) {
	client := e.Client
	if client == nil {
		client = http.DefaultClient
	}
	req, err := e.request(http.MethodGet, "/v1/models", nil)
	if err != nil {
		return nil, Errorf("%w", err)
	}
	got, err := client.Do(req)
	if err != nil {
		return nil, Errorf("%w", err)
	}
	defer func() { _ = got.Body.Close() }()
	if got.StatusCode != 200 {
		return nil, Errorf("bad status code %d", got.StatusCode)
	}
	var m infoWrapper
	err = doBodyRead(got.Body, &m)
	if err != nil {
		return nil, Errorf("%w", err)
	}
	if len(m.Data) == 0 {
		return nil, nil
	}
	return m.Data, nil
}

func doBodyRead[T any](body io.Reader, v *T) error {
	err := json.NewDecoder(body).Decode(v)
	if err != nil {
		return Errorf("%w", err)
	}
	return nil
}

func (e E) request(method string, path string, body io.Reader) (*http.Request, error) {
	e.Host.Path = path
	req, err := http.NewRequest(method, e.Host.String(), body)
	if err != nil {
		return nil, Errorf("%w", err)
	}
	for k, v := range e.Headers {
		req.Header.Set(k, v)
	}
	return req, nil
}

type infoWrapper struct {
	Data   []InfoData `json:"data,omitempty"`
	Object string     `json:"object,omitempty"`
}
type Status struct {
	Value  string   `json:"value,omitempty"`
	Args   []string `json:"args,omitempty"`
	Preset string   `json:"preset,omitempty"`
}
type Architecture struct {
	InputModalities  []string `json:"input_modalities,omitempty"`
	OutputModalities []string `json:"output_modalities,omitempty"`
}
type Meta struct {
	VocabType int    `json:"vocab_type,omitempty"`
	NVocab    int    `json:"n_vocab,omitempty"`
	NCtx      int    `json:"n_ctx,omitempty"`
	NCtxTrain int    `json:"n_ctx_train,omitempty"`
	NEmbd     int    `json:"n_embd,omitempty"`
	NParams   int64  `json:"n_params,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Ftype     string `json:"ftype,omitempty"`
}
type InfoData struct {
	ID            string        `json:"id,omitempty"`
	Aliases       []any         `json:"aliases,omitempty"`
	Tags          []any         `json:"tags,omitempty"`
	Object        string        `json:"object,omitempty"`
	OwnedBy       string        `json:"owned_by,omitempty"`
	Created       int           `json:"created,omitempty"`
	Status        *Status       `json:"status,omitempty"`
	Architecture  *Architecture `json:"architecture,omitempty"`
	Source        string        `json:"source,omitempty"`
	CanRemove     bool          `json:"can_remove,omitempty"`
	ContextLength int           `json:"context_length,omitempty"`
	Meta          *Meta         `json:"meta,omitempty"`
}
type InfoDatas []InfoData

func (in InfoDatas) IDS() []string {
	if len(in) == 0 {
		return nil
	}
	ids := make([]string, len(in))
	for i := range in {
		ids[i] = in[i].ID
	}
	return ids
}
