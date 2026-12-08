package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/certimate-go/certimate/pkg/plugin"
)

type accessConfig struct {
	ServerURL string `json:"serverUrl"`
	APIKey    string `json:"apiKey"`
	Session   string `json:"session"`
	ChatID    string `json:"chatId"`
}

func (*server) Process(ctx context.Context, req *plugin.Request, _ *slog.Logger) (*plugin.Result, error) {
	var access accessConfig
	if req.AccessConfigJSON != "" {
		if err := json.Unmarshal([]byte(req.AccessConfigJSON), &access); err != nil {
			return nil, errors.New("invalid notification access configuration")
		}
	}

	if strings.TrimSpace(access.ServerURL) == "" {
		return nil, errors.New("serverUrl is required")
	}
	if strings.TrimSpace(access.ChatID) == "" {
		return nil, errors.New("chatId is required")
	}

	if err := notify(ctx, access, req.Notify.Subject, req.Notify.Message); err != nil {
		return nil, err
	}
	return &plugin.Result{Notify: &plugin.NotifyResult{}}, nil
}

func notify(ctx context.Context, access accessConfig, subject, message string) error {
	endpoint, err := parseURL(access.ServerURL)
	if err != nil {
		return err
	}
	session := access.Session
	if session == "" {
		session = "default"
	}
	headers := http.Header{}
	if access.APIKey != "" {
		headers.Set("X-Api-Key", access.APIKey)
	}
	body, err := sendJSON(ctx, endpoint.JoinPath("api", "sendText").String(), headers, map[string]string{
		"session": session, "chatId": access.ChatID, "text": "*" + subject + "*\n" + message,
	})
	if err != nil {
		return err
	}
	var response struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(body, &response); err != nil || len(response.ID) == 0 ||
		bytes.Equal(response.ID, []byte("null")) || bytes.Equal(response.ID, []byte(`""`)) {
		return errors.New("WAHA did not return a message ID")
	}
	return nil
}

func sendJSON(ctx context.Context, endpoint string, headers http.Header, payload any) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, errors.New("failed to encode notification")
	}
	return send(ctx, http.MethodPost, endpoint, "application/json", bytes.NewReader(body), headers)
}

var client = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func send(ctx context.Context, method, endpoint, contentType string, body io.Reader, headers http.Header) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, errors.New("invalid notification URL")
	}
	for name, values := range headers {
		request.Header[name] = values
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("request to provider failed")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("provider returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		return nil, errors.New("failed to read provider response")
	}
	return data, nil
}

func parseURL(raw string) (*url.URL, error) {
	endpoint, err := url.Parse(raw)
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Fragment != "" {
		return nil, errors.New("notification URL must be an HTTP or HTTPS URL without user information or a fragment")
	}
	return endpoint, nil
}
