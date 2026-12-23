package reviewer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestClient(model, baseURL string) *OllamaClient {
	client := NewOllamaClient(model, baseURL)
	client.readyTimeout = 150 * time.Millisecond
	client.readyInterval = 10 * time.Millisecond
	return client
}

func TestNewOllamaClientNormalizesBaseURL(t *testing.T) {
	client := NewOllamaClient("qwen2:7b", "  http://ollama.example.com:11434/ ")
	if client.BaseURL() != "http://ollama.example.com:11434" {
		t.Errorf("BaseURL() = %q, want %q", client.BaseURL(), "http://ollama.example.com:11434")
	}

	client = NewOllamaClient("qwen2:7b", "")
	if client.BaseURL() != DefaultOllamaURL {
		t.Errorf("BaseURL() = %q, want %q", client.BaseURL(), DefaultOllamaURL)
	}
}

func TestOllamaClientUsesDefaultLocalServer(t *testing.T) {
	tests := map[string]bool{
		"http://localhost:11434":          true,
		"http://127.0.0.1:11434":          true,
		"http://[::1]:11434":              true,
		"http://localhost:11435":          false,
		"http://ollama.example.com:11434": false,
		"http://10.0.0.5:11434":           false,
	}
	for baseURL, want := range tests {
		client := NewOllamaClient("qwen2:7b", baseURL)
		if got := client.usesDefaultLocalServer(); got != want {
			t.Errorf("usesDefaultLocalServer() for %q = %v, want %v", baseURL, got, want)
		}
	}
}

func TestGenerateReviewUsesConfiguredBaseURL(t *testing.T) {
	var gotPath, gotModel string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		var req OllamaRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			gotModel = req.Model
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"response":"looks good","done":true}`)
	}))
	defer server.Close()

	client := newTestClient("qwen2:7b", server.URL+"/")
	review, err := client.GenerateReview(context.Background(), "diff --git a/main.go b/main.go")
	if err != nil {
		t.Fatalf("GenerateReview() unexpected error: %v", err)
	}
	if review != "looks good" {
		t.Errorf("GenerateReview() = %q, want %q", review, "looks good")
	}
	if gotPath != "/api/generate" {
		t.Errorf("request path = %q, want %q", gotPath, "/api/generate")
	}
	if gotModel != "qwen2:7b" {
		t.Errorf("request model = %q, want %q", gotModel, "qwen2:7b")
	}
}

func TestSetupRemoteOllamaPullsMissingModel(t *testing.T) {
	var pulled string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			io.WriteString(w, `{"models":[{"name":"other:latest"}]}`)
		case "/api/pull":
			var req OllamaPullRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
				pulled = req.Model
			}
			io.WriteString(w, `{"status":"success"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := newTestClient("qwen2:7b", server.URL)
	if err := client.SetupOllama(context.Background()); err != nil {
		t.Fatalf("SetupOllama() unexpected error: %v", err)
	}
	if pulled != "qwen2:7b" {
		t.Errorf("pulled model = %q, want %q", pulled, "qwen2:7b")
	}
	client.Cleanup()
}

func TestSetupRemoteOllamaSkipsPullWhenModelExists(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			io.WriteString(w, `{"models":[{"name":"qwen2:7b"}]}`)
		case "/api/pull":
			t.Error("model already exists, pull must not be called")
			http.Error(w, "unexpected pull", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := newTestClient("qwen2:7b", server.URL)
	if err := client.SetupOllama(context.Background()); err != nil {
		t.Fatalf("SetupOllama() unexpected error: %v", err)
	}
}

func TestSetupRemoteOllamaUnreachable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := server.URL
	server.Close()

	client := newTestClient("qwen2:7b", url)
	err := client.SetupOllama(context.Background())
	if err == nil {
		t.Fatal("SetupOllama() expected error for unreachable server")
	}
	if !strings.Contains(err.Error(), url) {
		t.Errorf("error %q should mention the configured URL", err)
	}
	if !strings.Contains(err.Error(), "not reachable") {
		t.Errorf("error %q should say the server is not reachable", err)
	}
}
