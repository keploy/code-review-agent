package config

import (
	"os"
	"strings"
	"testing"
)

func TestNormalizeOllamaURL(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "empty uses default", input: "", want: DefaultOllamaURL},
		{name: "whitespace uses default", input: "   ", want: DefaultOllamaURL},
		{name: "local default", input: "http://localhost:11434", want: "http://localhost:11434"},
		{name: "trailing slash removed", input: "http://localhost:11434/", want: "http://localhost:11434"},
		{name: "remote https with path", input: "https://ollama.example.com/ollama/", want: "https://ollama.example.com/ollama"},
		{name: "trimmed spaces", input: "  http://10.0.0.5:11434  ", want: "http://10.0.0.5:11434"},
		{name: "missing scheme", input: "localhost:11434", wantErr: true},
		{name: "unsupported scheme", input: "ftp://localhost:11434", wantErr: true},
		{name: "missing host", input: "http://", wantErr: true},
		{name: "query not allowed", input: "http://localhost:11434?x=1", wantErr: true},
		{name: "fragment not allowed", input: "http://localhost:11434#frag", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeOllamaURL(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("normalizeOllamaURL(%q) expected error, got %q", tt.input, got)
				}
				if !strings.Contains(err.Error(), "ollama-url") {
					t.Errorf("error %q should mention ollama-url", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeOllamaURL(%q) unexpected error: %v", tt.input, err)
			}
			if got != tt.want {
				t.Errorf("normalizeOllamaURL(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestLoadFromEnvOllamaURLDefault(t *testing.T) {
	t.Setenv("INPUT_GITHUB-TOKEN", "test-token")
	t.Setenv("INPUT_OLLAMA-URL", "")
	t.Setenv("INPUT_OLLAMA_URL", "")

	cfg, err := LoadFromEnv()
	if err != nil {
		t.Fatalf("LoadFromEnv() unexpected error: %v", err)
	}
	if cfg.OllamaURL != DefaultOllamaURL {
		t.Errorf("OllamaURL = %q, want %q", cfg.OllamaURL, DefaultOllamaURL)
	}
}

func TestLoadFromEnvOllamaURLCustom(t *testing.T) {
	t.Setenv("INPUT_GITHUB-TOKEN", "test-token")
	t.Setenv("INPUT_OLLAMA-URL", "http://my-ollama-server:11434/")
	t.Setenv("INPUT_OLLAMA_URL", "")

	cfg, err := LoadFromEnv()
	if err != nil {
		t.Fatalf("LoadFromEnv() unexpected error: %v", err)
	}
	if cfg.OllamaURL != "http://my-ollama-server:11434" {
		t.Errorf("OllamaURL = %q, want %q", cfg.OllamaURL, "http://my-ollama-server:11434")
	}
}

func TestLoadFromEnvOllamaURLUnderscore(t *testing.T) {
	t.Setenv("INPUT_GITHUB-TOKEN", "test-token")
	t.Setenv("INPUT_OLLAMA-URL", "")
	if err := os.Unsetenv("INPUT_OLLAMA-URL"); err != nil {
		t.Fatalf("failed to unset INPUT_OLLAMA-URL: %v", err)
	}
	t.Setenv("INPUT_OLLAMA_URL", "https://ollama.example.com")

	cfg, err := LoadFromEnv()
	if err != nil {
		t.Fatalf("LoadFromEnv() unexpected error: %v", err)
	}
	if cfg.OllamaURL != "https://ollama.example.com" {
		t.Errorf("OllamaURL = %q, want %q", cfg.OllamaURL, "https://ollama.example.com")
	}
}

func TestLoadFromEnvOllamaURLInvalid(t *testing.T) {
	t.Setenv("INPUT_GITHUB-TOKEN", "test-token")
	t.Setenv("INPUT_OLLAMA-URL", "not-a-url")
	t.Setenv("INPUT_OLLAMA_URL", "")

	_, err := LoadFromEnv()
	if err == nil {
		t.Fatal("LoadFromEnv() expected error for malformed ollama-url")
	}
	if !strings.Contains(err.Error(), "ollama-url") {
		t.Errorf("error %q should mention ollama-url", err)
	}
}
