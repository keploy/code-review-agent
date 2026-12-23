package reviewer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

// DefaultOllamaURL is used when no custom Ollama URL is configured.
const DefaultOllamaURL = "http://localhost:11434"

type OllamaClient struct {
	baseURL    string
	httpClient *http.Client
	model      string

	// startedLocal is true only when this client installed and started a local Ollama service.
	startedLocal  bool
	readyTimeout  time.Duration
	readyInterval time.Duration
}

type OllamaRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	Stream bool   `json:"stream"`
}

type OllamaResponse struct {
	Response string `json:"response"`
	Done     bool   `json:"done"`
}

type OllamaTagsResponse struct {
	Models []struct {
		Name  string `json:"name"`
		Model string `json:"model"`
	} `json:"models"`
}

type OllamaPullRequest struct {
	Model  string `json:"model"`
	Stream bool   `json:"stream"`
}

func NewOllamaClient(model, baseURL string) *OllamaClient {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultOllamaURL
	}
	return &OllamaClient{
		baseURL: baseURL,
		httpClient: &http.Client{
			Timeout: 4000 * time.Second, // 4000 seconds for large models
		},
		model:         model,
		readyTimeout:  120 * time.Second,
		readyInterval: 2 * time.Second,
	}
}

// BaseURL returns the normalized base URL of the Ollama server.
func (c *OllamaClient) BaseURL() string {
	return c.baseURL
}

// usesDefaultLocalServer reports whether the configured URL is the default local
// Ollama server that this action installs and starts itself.
func (c *OllamaClient) usesDefaultLocalServer() bool {
	parsed, err := url.Parse(c.baseURL)
	if err != nil {
		return false
	}
	if parsed.Scheme != "http" || parsed.Port() != "11434" {
		return false
	}
	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func (c *OllamaClient) SetupOllama(ctx context.Context) error {
	if !c.usesDefaultLocalServer() {
		return c.setupExternalOllama(ctx)
	}
	return c.setupLocalOllama(ctx)
}

func (c *OllamaClient) setupExternalOllama(ctx context.Context) error {
	fmt.Printf("🌐 Using external Ollama server at %s\n", c.baseURL)

	if err := c.waitForService(ctx); err != nil {
		return fmt.Errorf("Ollama server at %s is not reachable: %w", c.baseURL, err)
	}

	present, err := c.hasModel(ctx)
	if err != nil {
		return fmt.Errorf("failed to query models from Ollama server at %s: %w", c.baseURL, err)
	}
	if present {
		fmt.Printf("✅ Model %s is already available on %s\n", c.model, c.baseURL)
		return nil
	}

	fmt.Printf("📥 Pulling model %s on %s...\n", c.model, c.baseURL)
	if err := c.pullModel(ctx); err != nil {
		return fmt.Errorf("failed to pull model %s on %s: %w", c.model, c.baseURL, err)
	}

	fmt.Println("✅ Ollama setup complete")
	return nil
}

func (c *OllamaClient) setupLocalOllama(ctx context.Context) error {
	fmt.Println("🔧 Setting up Ollama...")

	// Install Ollama
	cmd := exec.CommandContext(ctx, "bash", "-c", "curl -fsSL https://ollama.com/install.sh | sh")
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to install Ollama: %w (output: %s)", err, string(output))
	}

	// --- IMPROVEMENT: Verify installation and use absolute path ---
	ollamaPath := "/usr/local/bin/ollama"
	if _, err := os.Stat(ollamaPath); os.IsNotExist(err) {
		return fmt.Errorf("ollama binary not found at %s after installation. The install script might have failed or installed it elsewhere", ollamaPath)
	}
	fmt.Printf("✅ Ollama binary found at %s\n", ollamaPath)
	// --- END IMPROVEMENT ---

	fmt.Println("🚀 Starting Ollama service with logging...")
	logFile, err := os.Create("ollama_serve.log")
	if err != nil {
		return fmt.Errorf("failed to create ollama log file: %w", err)
	}
	defer logFile.Close()

	// Start the service using the absolute path
	cmd = exec.CommandContext(ctx, ollamaPath, "serve")
	cmd.Stdout = logFile
	cmd.Stderr = logFile

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start Ollama service: %w", err)
	}
	c.startedLocal = true

	// Wait for service to be ready
	serviceReady := c.waitForService(ctx)
	if serviceReady != nil {
		logContent, _ := os.ReadFile("ollama_serve.log")
		errorMsg := fmt.Sprintf("Ollama service failed to start within timeout. Log output:\n---\n%s\n---", string(logContent))
		return fmt.Errorf("%s: %w", errorMsg, serviceReady)
	}

	// Pull model using the absolute path
	fmt.Printf("📥 Pulling model %s...\n", c.model)
	cmd = exec.CommandContext(ctx, ollamaPath, "pull", c.model)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to pull model %s: %w (output: %s)", c.model, err, string(output))
	}

	fmt.Println("✅ Ollama setup complete")
	return nil
}

// waitForService polls the Ollama server until it responds or the timeout is reached.
func (c *OllamaClient) waitForService(ctx context.Context) error {
	fmt.Println("⏳ Waiting for Ollama service to be ready...")
	deadline := time.Now().Add(c.readyTimeout)
	for {
		if c.isServiceReady(ctx) {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("timed out after %s", c.readyTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.readyInterval):
		}
	}
}

func (c *OllamaClient) isServiceReady(ctx context.Context) bool {
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, "GET", c.baseURL+"/api/tags", nil)
	if err != nil {
		return false
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == 200
}

// hasModel reports whether the configured model is already available on the server.
func (c *OllamaClient) hasModel(ctx context.Context) (bool, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, "GET", c.baseURL+"/api/tags", nil)
	if err != nil {
		return false, fmt.Errorf("failed to create request: %w", err)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return false, fmt.Errorf("failed to read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("Ollama API error: %d - %s", resp.StatusCode, string(body))
	}

	var tags OllamaTagsResponse
	if err := json.Unmarshal(body, &tags); err != nil {
		return false, fmt.Errorf("failed to unmarshal response: %w", err)
	}
	for _, m := range tags.Models {
		if m.Name == c.model || m.Model == c.model {
			return true, nil
		}
		if !strings.Contains(c.model, ":") && (m.Name == c.model+":latest" || m.Model == c.model+":latest") {
			return true, nil
		}
	}
	return false, nil
}

// pullModel pulls the configured model through the Ollama HTTP API.
func (c *OllamaClient) pullModel(ctx context.Context) error {
	payload, err := json.Marshal(OllamaPullRequest{
		Model:  c.model,
		Stream: false,
	})
	if err != nil {
		return fmt.Errorf("failed to marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/api/pull", bytes.NewBuffer(payload))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Ollama API error: %d - %s", resp.StatusCode, string(body))
	}
	return nil
}

func (c *OllamaClient) GenerateReview(ctx context.Context, diff string) (string, error) {
	prompt := BuildReviewPrompt(diff)

	request := OllamaRequest{
		Model:  c.model,
		Prompt: prompt,
		Stream: false,
	}

	jsonData, err := json.Marshal(request)
	if err != nil {
		return "", fmt.Errorf("failed to marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/api/generate", bytes.NewBuffer(jsonData))
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("Ollama API error: %d - %s", resp.StatusCode, string(body))
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read response: %w", err)
	}

	var response OllamaResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return "", fmt.Errorf("failed to unmarshal response: %w", err)
	}

	return c.cleanResponse(response.Response), nil
}

func (c *OllamaClient) cleanResponse(response string) string {
	// Remove thinking process if present
	lines := []string{}
	skipThinking := false

	for _, line := range []string{response} {
		if line == "Thinking..." {
			skipThinking = true
			continue
		}
		if line == "...done thinking." {
			skipThinking = false
			continue
		}
		if !skipThinking {
			lines = append(lines, line)
		}
	}

	if len(lines) > 0 {
		return lines[0]
	}
	return response
}

func (c *OllamaClient) Cleanup() {
	if !c.startedLocal {
		return
	}
	fmt.Println("🧹 Cleaning up Ollama service...")
	exec.Command("pkill", "-f", "ollama serve").Run()
}
