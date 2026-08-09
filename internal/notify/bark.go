package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Bark struct {
	Client *http.Client
}

func NewBark() *Bark {
	return &Bark{Client: &http.Client{Timeout: 12 * time.Second}}
}

func (b *Bark) Send(ctx context.Context, server, key, title, body string) error {
	server = strings.TrimSpace(server)
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("Bark Key 为空")
	}
	if server == "" {
		server = "https://api.day.app"
	}
	server = strings.TrimRight(server, "/")

	if strings.HasSuffix(strings.ToLower(server), "/push") {
		payload := map[string]any{
			"title":      title,
			"body":       body,
			"device_key": key,
			"group":      "PTWatch",
		}
		raw, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server, bytes.NewReader(raw))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := b.Client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("Bark HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
		}
		return nil
	}

	endpoint := fmt.Sprintf("%s/%s/%s/%s",
		server,
		url.PathEscape(key),
		url.PathEscape(title),
		url.PathEscape(body),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := b.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
		return fmt.Errorf("Bark HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}
