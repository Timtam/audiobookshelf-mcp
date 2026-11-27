package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// taskProgressWait is how long the tasks tool listens for the progress of
// running tasks.
var taskProgressWait = 3 * time.Second

// socketRequest sends one request of the long-polling transport of Socket.IO
// and returns the packets the server answers with.
func socketRequest(ctx context.Context, method, socketURL, packets string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, method, socketURL, strings.NewReader(packets))
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	if packets != "" {
		req.Header.Set("Content-Type", "text/plain;charset=UTF-8")
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("call ABS events: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ABS events returned %s: %s", resp.Status, string(body))
	}
	return string(body), nil
}

// readTaskProgress listens to the events of Audiobookshelf until it has seen
// the progress of every given library item or taskProgressWait is over, and
// returns the progress in percent by item.
//
// Audiobookshelf reports the progress of M4B conversions and of metadata
// embedding only as Socket.IO events, and only to admins. The long-polling
// transport of Socket.IO gets by with plain HTTP requests: a GET opens the
// session, a POST sends packets and a GET waits for the next ones. Packet 40
// joins the default namespace, 42 carries an event and 1 closes the session.
func readTaskProgress(ctx context.Context, baseURL, token string, itemIDs []string) (map[string]float64, error) {
	ctx, cancel := context.WithTimeout(ctx, taskProgressWait)
	defer cancel()

	socketURL := baseURL + "/socket.io/?EIO=4&transport=polling"
	opened, err := socketRequest(ctx, http.MethodGet, socketURL, "")
	if err != nil {
		return nil, err
	}
	var session struct {
		Sid string `json:"sid"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(opened, "0")), &session); err != nil || session.Sid == "" {
		return nil, fmt.Errorf("ABS events answered the handshake with %q", opened)
	}
	socketURL += "&sid=" + url.QueryEscape(session.Sid)
	// Without this the user of the token stays listed as online until the session times out
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), taskProgressWait)
		defer cancel()
		socketRequest(closeCtx, http.MethodPost, socketURL, "1")
	}()

	// Audiobookshelf takes the token as an event, once the namespace has confirmed the connection
	auth, _ := json.Marshal([]string{"auth", token})
	if _, err := socketRequest(ctx, http.MethodPost, socketURL, "40"); err != nil {
		return nil, err
	}
	if _, err := socketRequest(ctx, http.MethodGet, socketURL, ""); err != nil {
		return nil, err
	}
	if _, err := socketRequest(ctx, http.MethodPost, socketURL, "42"+string(auth)); err != nil {
		return nil, err
	}

	progress := map[string]float64{}
	for len(progress) < len(itemIDs) {
		packets, err := socketRequest(ctx, http.MethodGet, socketURL, "")
		if err != nil {
			// The wait is over: what was reported until now is the result
			if ctx.Err() != nil {
				break
			}
			return progress, err
		}
		for _, packet := range strings.Split(packets, "\x1e") {
			var event []json.RawMessage
			if !strings.HasPrefix(packet, "42") || json.Unmarshal([]byte(packet[2:]), &event) != nil || len(event) < 2 {
				continue
			}
			var name string
			json.Unmarshal(event[0], &name)
			switch name {
			case "auth_failed":
				return progress, fmt.Errorf("ABS events did not accept the token")
			case "task_progress":
				var data struct {
					LibraryItemID string  `json:"libraryItemId"`
					Progress      float64 `json:"progress"`
				}
				if json.Unmarshal(event[1], &data) == nil && slices.Contains(itemIDs, data.LibraryItemID) {
					progress[data.LibraryItemID] = data.Progress
				}
			}
		}
	}
	return progress, nil
}
