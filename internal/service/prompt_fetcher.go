package service

import (
	"encoding/json"
	"fmt"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/config"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/pkg/logger"
	"go.uber.org/zap"
	"net/http"
	"net/url"
	"strings"
)

type PromptFetcher struct {
	baseURL string
	path    string
	token   string
	client  *http.Client
}

type promptResponse struct {
	Code    int    `json:"code"`
	Msg     string `json:"msg"`
	Message string `json:"message"`
	Data    struct {
		Prompt string `json:"prompt"`
	} `json:"data"`
}

func NewPromptFetcher(cfg config.PromptConfig) *PromptFetcher {
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	return &PromptFetcher{
		baseURL: baseURL,
		path:    cfg.Path,
		token:   cfg.Token,
		client: &http.Client{
			Timeout: cfg.Timeout,
		},
	}
}

func (p *PromptFetcher) BaseURL() string {
	return p.baseURL
}

func (p *PromptFetcher) FetchCompanionPrompt(deviceID, sessionID string) (string, error) {
	if p.baseURL == "" {
		return "", fmt.Errorf("prompt base url not configured")
	}

	query := url.Values{}
	query.Set("device_id", deviceID)
	if strings.TrimSpace(sessionID) != "" {
		query.Set("session_id", sessionID)
	}

	endpoint := p.baseURL + p.path
	if strings.Contains(endpoint, "?") {
		endpoint = endpoint + "&" + query.Encode()
	} else {
		endpoint = endpoint + "?" + query.Encode()
	}

	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	if p.token != "" {
		req.Header.Set("X-Reminder-Token", p.token)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("prompt fetch failed: status=%d", resp.StatusCode)
	}

	var body promptResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", err
	}

	if body.Code != 0 && body.Code != 200 {
		msg := body.Message
		if msg == "" {
			msg = body.Msg
		}
		if msg == "" {
			msg = "prompt response not ok"
		}
		return "", fmt.Errorf(msg)
	}

	prompt := strings.TrimSpace(body.Data.Prompt)
	if prompt == "" {
		return "", fmt.Errorf("prompt is empty")
	}

	logger.Debug("prompt fetched",
		zap.String("device_id", deviceID),
		zap.String("session_id", sessionID),
		zap.Int("prompt_length", len([]rune(prompt))))

	return prompt, nil
}

func (p *PromptFetcher) HasConfig() bool {
	return p.baseURL != ""
}
