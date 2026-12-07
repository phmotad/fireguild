package embed

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClient(t *testing.T) {
	var batches [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" || r.Header.Get("Authorization") != "Bearer k" {
			http.Error(w, "bad request "+r.URL.Path, 400)
			return
		}
		var req request
		json.NewDecoder(r.Body).Decode(&req)
		if req.Model != "m" || req.Dimensions != 3 {
			http.Error(w, "bad body", 400)
			return
		}
		batches = append(batches, req.Input)
		// Answer out of order: the client must sort by index.
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		var data []item
		for i := len(req.Input) - 1; i >= 0; i-- {
			data = append(data, item{i, []float32{float32(len(req.Input[i])), 0, 1}})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()
	t.Setenv("EMB_KEY", "k")
	e, err := New(Config{BaseURL: srv.URL + "/v1/", Model: "m", APIKeyEnv: "EMB_KEY", Dimensions: 3, Batch: 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	vecs, err := e.Embed(context.Background(), []string{"a", "bb", "ccc"})
	if err != nil {
		t.Fatal(err)
	}
	if len(batches) != 2 || len(vecs) != 3 || vecs[0][0] != 1 || vecs[1][0] != 2 || vecs[2][0] != 3 {
		t.Fatalf("batches %v vecs %v", batches, vecs)
	}
}

func TestClientErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"invalid api key"}}`, http.StatusUnauthorized)
	}))
	defer srv.Close()
	e, _ := New(Config{BaseURL: srv.URL, Model: "m"}, nil)
	if _, err := e.Embed(context.Background(), []string{"x"}); !errors.Is(err, ErrAPI) {
		t.Fatalf("got %v", err)
	}
	if e, err := New(Config{}, nil); e != nil || err != nil {
		t.Fatal("no model means no embeddings")
	}
	if _, err := New(Config{Model: "m", BaseURL: "ftp://x"}, nil); err == nil {
		t.Fatal("bad base URL")
	}
}
