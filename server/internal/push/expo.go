package push

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// ExpoURL is the Expo push service's send endpoint.
const ExpoURL = "https://exp.host/--/api/v2/push/send"

// Expo sends through the Expo push service in batches of 100, its limit. A
// non-empty accessToken authenticates the project when push security is on.
func Expo(client *http.Client, url, accessToken string) Sender {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return func(ctx context.Context, msgs []Message) ([]string, error) {
		var dead []string
		for start := 0; start < len(msgs); start += 100 {
			batch := msgs[start:min(start+100, len(msgs))]
			body, err := json.Marshal(batch)
			if err != nil {
				return dead, err
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
			if err != nil {
				return dead, err
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json")
			if accessToken != "" {
				req.Header.Set("Authorization", "Bearer "+accessToken)
			}
			resp, err := client.Do(req)
			if err != nil {
				return dead, err
			}
			var out struct {
				Data []struct {
					Status  string `json:"status"`
					Details struct {
						Error string `json:"error"`
					} `json:"details"`
				} `json:"data"`
			}
			err = json.NewDecoder(resp.Body).Decode(&out)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return dead, fmt.Errorf("expo push: status %d", resp.StatusCode)
			}
			if err != nil {
				return dead, fmt.Errorf("expo push: %w", err)
			}
			// Tickets come back in the order of the messages sent.
			for i, t := range out.Data {
				if i < len(batch) && t.Status == "error" && t.Details.Error == "DeviceNotRegistered" {
					dead = append(dead, batch[i].To)
				}
			}
		}
		return dead, nil
	}
}
