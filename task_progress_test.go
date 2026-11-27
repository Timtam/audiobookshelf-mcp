package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
)

// eventsFixture answers like the long-polling transport of the Socket.IO
// server of Audiobookshelf. After the sign-in it hands out the given packets,
// one answer per poll, and then keeps the polls waiting.
type eventsFixture struct {
	packets []string

	mu     sync.Mutex
	polls  int
	token  string
	closed bool
}

func (f *eventsFixture) serve(w http.ResponseWriter, r *http.Request) {
	sid := r.URL.Query().Get("sid")
	switch {
	case r.Method == http.MethodGet && sid == "":
		f.mu.Lock()
		f.polls = 0
		f.mu.Unlock()
		fmt.Fprint(w, `0{"sid":"session-1","upgrades":["websocket"],"pingInterval":25000,"pingTimeout":20000,"maxPayload":1000000}`)
	case sid != "session-1":
		http.Error(w, `{"code":1,"message":"Session ID unknown"}`, http.StatusBadRequest)
	case r.Method == http.MethodPost:
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		if packet := string(body); packet == "1" {
			f.closed = true
		} else if strings.HasPrefix(packet, `42["auth",`) {
			var event []string
			json.Unmarshal(body[2:], &event)
			f.token = event[1]
		}
		f.mu.Unlock()
		fmt.Fprint(w, "ok")
	default:
		f.mu.Lock()
		poll := f.polls
		f.polls++
		f.mu.Unlock()
		switch {
		case poll == 0:
			fmt.Fprint(w, `40{"sid":"socket-1"}`)
		case poll <= len(f.packets):
			fmt.Fprint(w, f.packets[poll-1])
		default:
			<-r.Context().Done()
		}
	}
}

func (f *eventsFixture) state() (token string, closed bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.token, f.closed
}

func taskJSON(action, itemID string, startedAt time.Time) map[string]interface{} {
	task := map[string]interface{}{
		"id": "task-" + action, "action": action, "title": "Title of " + action, "description": nil,
		"error": nil, "isFailed": false, "isFinished": false, "startedAt": startedAt.UnixMilli(),
		"data": map[string]interface{}{"libraryId": "lib-1"},
	}
	if itemID != "" {
		task["description"] = `Encoding audiobook "Das Paket" into a single m4b file.`
		task["data"] = map[string]interface{}{
			"libraryItemId":      itemID,
			"encodeOptions":      map[string]interface{}{"bitrate": "64k", "codec": "aac", "channels": "2"},
			"originalTrackPaths": []string{"/audiobooks/Das Paket/01.mp3"},
			"ffmpeg":             map[string]interface{}{"options": map[string]interface{}{}},
		}
	}
	return task
}

// tasksFixtureServer answers the task list and, if events are given, the
// events of Audiobookshelf.
func tasksFixtureServer(t *testing.T, events *eventsFixture, tasks ...map[string]interface{}) *recordingServer {
	t.Helper()
	return newRecordingServer(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/tasks" && r.URL.RawQuery == "include=queue":
			json.NewEncoder(w).Encode(map[string]interface{}{
				"tasks": tasks,
				"queuedTaskData": map[string]interface{}{
					"embedMetadata": []interface{}{
						map[string]interface{}{"libraryItemId": "book-2", "metadataObject": map[string]interface{}{"title": "Der Insasse"}, "audioFiles": []interface{}{}},
					},
				},
			})
		case r.URL.Path == "/socket.io/" && events != nil:
			events.serve(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

type tasksOutcome struct {
	Tasks    []taskSummary `json:"tasks"`
	Queued   []queuedEmbed `json:"queued_metadata_embeds"`
	Warnings []string      `json:"warnings"`
}

func callTasksTool(t *testing.T, recorder *recordingServer, extra map[string]interface{}) (tasksOutcome, string) {
	t.Helper()
	params := map[string]interface{}{"base_url": recorder.URL, "token": "test-token"}
	for k, v := range extra {
		params[k] = v
	}
	result := callRegisteredTool(t, newMCPServer(), "tasks", params)
	if result.IsError {
		t.Fatalf("result returned error: %v", result)
	}
	var got tasksOutcome
	decodeResultText(t, result, &got)
	return got, result.Content[0].(mcp.TextContent).Text
}

// setTaskProgressWait shortens the time the tasks tool listens for progress.
func setTaskProgressWait(t *testing.T, wait time.Duration) {
	t.Helper()
	previous := taskProgressWait
	taskProgressWait = wait
	t.Cleanup(func() { taskProgressWait = previous })
}

func TestTasksTool(t *testing.T) {
	startedAt := time.Now().Add(-90 * time.Second)
	events := &eventsFixture{packets: []string{
		`42["user_online",{"id":"user-1"}]` + "\x1e" + `42["init",{"userId":"user-1"}]`,
		`42["track_progress",{"libraryItemId":"book-1","ino":"1","progress":80}]`,
		`42["task_progress",{"libraryItemId":"book-9","progress":10}]` + "\x1e" + `42["task_progress",{"libraryItemId":"book-1","progress":41.26}]`,
	}}
	recorder := tasksFixtureServer(t, events, taskJSON("encode-m4b", "book-1", startedAt), taskJSON("library-scan", "", startedAt))
	defer recorder.Close()

	called := time.Now()
	all, text := callTasksTool(t, recorder, nil)
	if elapsed := time.Since(called); elapsed > taskProgressWait/2 {
		t.Errorf("expected the tool to answer as soon as the progress is known, it took %s", elapsed)
	}
	if len(all.Tasks) != 2 || len(all.Queued) != 1 || len(all.Warnings) != 0 {
		t.Fatalf("expected two tasks, one queued book and no warnings, got %+v", all)
	}
	encode := all.Tasks[0]
	if encode.Action != "encode-m4b" || encode.ItemID != "book-1" || !strings.Contains(encode.Description, "Das Paket") {
		t.Errorf("unexpected conversion task %+v", encode)
	}
	if encode.StartedAt != startedAt.UTC().Format(time.RFC3339) || encode.RunningSec < 90 || encode.RunningSec > 120 {
		t.Errorf("expected a task started %s that runs for about 90 seconds, got %s and %d seconds", startedAt.UTC().Format(time.RFC3339), encode.StartedAt, encode.RunningSec)
	}
	if encode.ProgressPercent == nil || *encode.ProgressPercent != 41.3 {
		t.Errorf("expected a progress of 41.3 percent, got %v", encode.ProgressPercent)
	}
	var options map[string]string
	if err := json.Unmarshal(encode.EncodeOptions, &options); err != nil || options["codec"] != "aac" || options["bitrate"] != "64k" {
		t.Errorf("expected the encoder options of the task, got %s", encode.EncodeOptions)
	}
	if scan := all.Tasks[1]; scan.Action != "library-scan" || scan.LibraryID != "lib-1" || scan.ItemID != "" || scan.EncodeOptions != nil || scan.ProgressPercent != nil {
		t.Errorf("unexpected scan task %+v", scan)
	}
	if want := (queuedEmbed{ItemID: "book-2", Title: "Der Insasse"}); all.Queued[0] != want {
		t.Errorf("expected queued book %+v, got %+v", want, all.Queued[0])
	}
	for _, internal := range []string{"originalTrackPaths", "ffmpeg", "audioFiles"} {
		if strings.Contains(text, internal) {
			t.Errorf("the result must not carry %q", internal)
		}
	}
	if token, closed := events.state(); token != "test-token" || !closed {
		t.Errorf("expected the tool to sign in with its token and to close the session, got token %q, closed %v", token, closed)
	}

	if running, _ := callTasksTool(t, recorder, map[string]interface{}{"item_id": "book-1"}); len(running.Tasks) != 1 || running.Tasks[0].ItemID != "book-1" || running.Tasks[0].ProgressPercent == nil || len(running.Queued) != 0 {
		t.Errorf("expected only the conversion of book-1 with its progress, got %+v", running)
	}
	if queued, text := callTasksTool(t, recorder, map[string]interface{}{"item_id": "book-2"}); len(queued.Tasks) != 0 || len(queued.Queued) != 1 || !strings.Contains(text, `"tasks": []`) {
		t.Errorf("expected only the queued book-2 and an empty task list, got %s", text)
	}
}

func TestTasksToolWithoutProgressEvents(t *testing.T) {
	setTaskProgressWait(t, 200*time.Millisecond)
	events := &eventsFixture{packets: []string{`42["init",{"userId":"user-1"}]`}}
	recorder := tasksFixtureServer(t, events, taskJSON("embed-metadata", "book-1", time.Now()))
	defer recorder.Close()

	// Audiobookshelf sends the progress only to admins and only while a task is working
	got, text := callTasksTool(t, recorder, nil)
	if len(got.Tasks) != 1 || got.Tasks[0].ProgressPercent != nil || len(got.Warnings) != 0 || strings.Contains(text, "progress_percent") {
		t.Errorf("expected the task without a progress and without a warning, got %s", text)
	}
	if _, closed := events.state(); !closed {
		t.Error("expected the tool to close the session after the wait")
	}
}

func TestTasksToolSkipsEventsWithoutProgressTasks(t *testing.T) {
	recorder := tasksFixtureServer(t, &eventsFixture{}, taskJSON("library-scan", "", time.Now()))
	defer recorder.Close()

	if got, _ := callTasksTool(t, recorder, nil); len(got.Tasks) != 1 || len(got.Warnings) != 0 {
		t.Errorf("expected the scan task and no warnings, got %+v", got)
	}
	for _, request := range recorder.Requests() {
		if request.Path == "/socket.io/" {
			t.Fatal("no events are needed for tasks that report no progress")
		}
	}
}

func TestTasksToolWarnsWhenEventsFail(t *testing.T) {
	tests := []struct {
		name    string
		events  *eventsFixture
		warning string
	}{
		{"events cannot be reached", nil, "404"},
		{"token is refused", &eventsFixture{packets: []string{`42["auth_failed",{"message":"Invalid token"}]`}}, "did not accept the token"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := tasksFixtureServer(t, tt.events, taskJSON("encode-m4b", "book-1", time.Now()))
			defer recorder.Close()

			got, _ := callTasksTool(t, recorder, nil)
			if len(got.Tasks) != 1 || got.Tasks[0].ProgressPercent != nil {
				t.Errorf("expected the task without a progress, got %+v", got.Tasks)
			}
			if len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "progress could not be read") || !strings.Contains(got.Warnings[0], tt.warning) {
				t.Errorf("expected a warning about the progress that mentions %q, got %v", tt.warning, got.Warnings)
			}
		})
	}
}
