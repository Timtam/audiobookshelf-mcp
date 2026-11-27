package main

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
)

func audioFile(codec string, bitRate float64, channels int) absAudioFile {
	return absAudioFile{Codec: codec, BitRate: bitRate, Channels: channels}
}

func TestM4bEncodePreset(t *testing.T) {
	tests := []struct {
		name  string
		files []absAudioFile
		want  m4bEncodeOptions
	}{
		{"MP3 is encoded as AAC at its own bitrate", []absAudioFile{audioFile("mp3", 64000, 2), audioFile("mp3", 64000, 2)}, m4bEncodeOptions{"aac", 64, 2}},
		{"AAC is copied", []absAudioFile{audioFile("aac", 125000, 2), audioFile("aac", 125000, 2)}, m4bEncodeOptions{"copy", 128, 2}},
		{"mixed codecs are encoded", []absAudioFile{audioFile("aac", 64000, 1), audioFile("mp3", 64000, 1)}, m4bEncodeOptions{"aac", 64, 1}},
		{"the average bitrate is rounded up to a common one", []absAudioFile{audioFile("mp3", 96000, 2), audioFile("mp3", 104000, 2)}, m4bEncodeOptions{"aac", 128, 2}},
		{"a bitrate above the common ones", []absAudioFile{audioFile("mp3", 320000, 2)}, m4bEncodeOptions{"aac", 192, 2}},
		{"unknown bitrate and channels", []absAudioFile{audioFile("mp3", 0, 0)}, m4bEncodeOptions{"aac", 128, 2}},
		{"surround becomes stereo", []absAudioFile{audioFile("mp3", 32000, 6)}, m4bEncodeOptions{"aac", 32, 2}},
		{"the highest channel count counts", []absAudioFile{audioFile("mp3", 64000, 1), audioFile("mp3", 64000, 2)}, m4bEncodeOptions{"aac", 64, 2}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := m4bEncodePreset(summarizeAudio(tt.files)); got != tt.want {
				t.Errorf("expected %+v, got %+v", tt.want, got)
			}
		})
	}
}

func audioFileJSON(index int, name, codec string, exclude bool) map[string]interface{} {
	return map[string]interface{}{
		"index": index, "ino": "ino-" + name, "duration": 1800.0, "exclude": exclude,
		"codec": codec, "bitRate": 64000.0, "channels": 1,
		"metadata": map[string]interface{}{"filename": name},
	}
}

func audioItemJSON(files ...map[string]interface{}) map[string]interface{} {
	items := make([]map[string]interface{}, 0, len(files))
	items = append(items, files...)
	return map[string]interface{}{
		"media": map[string]interface{}{
			"metadata":   map[string]interface{}{"title": "Das Paket"},
			"coverPath":  "/metadata/items/book-1/cover.jpg",
			"audioFiles": items,
			"chapters": []interface{}{
				map[string]interface{}{"id": 0, "start": 0.0, "end": 1800.0, "title": "Eins"},
				map[string]interface{}{"id": 1, "start": 1800.0, "end": 3600.0, "title": "Zwei"},
			},
		},
	}
}

// audioToolsFixtureServer answers like Audiobookshelf for the item book-1 and
// its tools. With forbidTools the tools are refused, as for a user who is not
// an admin.
func audioToolsFixtureServer(t *testing.T, item map[string]interface{}, forbidTools bool) *recordingServer {
	t.Helper()
	return newRecordingServer(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/items/book-1":
			json.NewEncoder(w).Encode(item)
		case forbidTools:
			http.Error(w, "Forbidden", http.StatusForbidden)
		case r.Method == http.MethodGet && r.URL.Path == "/api/items/book-1/metadata-object":
			json.NewEncoder(w).Encode(map[string]interface{}{"title": "Das Paket", "artist": "Sebastian Fitzek"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/tools/item/book-1/encode-m4b",
			r.Method == http.MethodPost && r.URL.Path == "/api/tools/item/book-1/embed-metadata",
			r.Method == http.MethodDelete && r.URL.Path == "/api/tools/item/book-1/encode-m4b":
			w.Write([]byte("OK"))
		default:
			http.NotFound(w, r)
		}
	})
}

// changeRequests returns the recorded requests that change something.
func changeRequests(recorder *recordingServer) []recordedRequest {
	var changes []recordedRequest
	for _, request := range recorder.Requests() {
		if request.Method != http.MethodGet {
			changes = append(changes, request)
		}
	}
	return changes
}

func audioToolParams(recorder *recordingServer, extra map[string]interface{}) map[string]interface{} {
	params := map[string]interface{}{"base_url": recorder.URL, "token": "test-token", "item_id": "book-1"}
	for k, v := range extra {
		params[k] = v
	}
	return params
}

func TestEncodeM4bTool(t *testing.T) {
	item := audioItemJSON(audioFileJSON(1, "01.mp3", "mp3", false), audioFileJSON(2, "02.mp3", "mp3", false), audioFileJSON(-1, "bonus.m4a", "aac", true))
	recorder := audioToolsFixtureServer(t, item, false)
	defer recorder.Close()

	result := callRegisteredTool(t, newMCPServer(), "encode_m4b", audioToolParams(recorder, nil))
	if result.IsError {
		t.Fatalf("dry run returned error: %v", result)
	}
	if len(changeRequests(recorder)) != 0 {
		t.Fatal("dry run must not start the conversion")
	}
	var preview struct {
		Title       string       `json:"title"`
		DryRun      bool         `json:"dry_run"`
		Started     bool         `json:"started"`
		AudioFiles  int          `json:"audio_files"`
		DurationSec float64      `json:"duration_sec"`
		Source      audioSummary `json:"source"`
		Codec       string       `json:"codec"`
		BitrateKbps int          `json:"bitrate_kbps"`
		Channels    int          `json:"channels"`
		Warnings    []string     `json:"warnings"`
	}
	decodeResultText(t, result, &preview)
	if !preview.DryRun || preview.Started || preview.Title != "Das Paket" {
		t.Errorf("expected an unstarted dry run of Das Paket, got %+v", preview)
	}
	if preview.AudioFiles != 2 || preview.DurationSec != 3600 {
		t.Errorf("expected the two included files with 3600 seconds, got %d files with %v seconds", preview.AudioFiles, preview.DurationSec)
	}
	if want := (audioSummary{Codecs: []string{"mp3"}, BitrateKbps: 64, Channels: 1}); !reflect.DeepEqual(preview.Source, want) {
		t.Errorf("expected source %+v, got %+v", want, preview.Source)
	}
	if preview.Codec != "aac" || preview.BitrateKbps != 64 || preview.Channels != 1 {
		t.Errorf("expected the preset aac, 64 kbit/s, mono, got %s, %d, %d", preview.Codec, preview.BitrateKbps, preview.Channels)
	}
	if len(preview.Warnings) != 1 || !strings.Contains(preview.Warnings[0], "metadata/cache/items/book-1") {
		t.Errorf("expected a warning that names the item cache, got %v", preview.Warnings)
	}

	tests := []struct {
		name          string
		params        map[string]interface{}
		expectedQuery string
	}{
		{"preset", map[string]interface{}{"dry_run": false}, "bitrate=64k&channels=1&codec=aac"},
		{"own options", map[string]interface{}{"dry_run": false, "codec": "opus", "bitrate": 96.0, "channels": 2.0}, "bitrate=96k&channels=2&codec=opus"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := callRegisteredTool(t, newMCPServer(), "encode_m4b", audioToolParams(recorder, tt.params))
			if result.IsError {
				t.Fatalf("start returned error: %v", result)
			}
			var outcome struct {
				Started bool `json:"started"`
			}
			decodeResultText(t, result, &outcome)
			if !outcome.Started {
				t.Error("expected the result to report the start")
			}
			got, _ := recorder.LastRequest()
			if got.Method != http.MethodPost || got.Path != "/api/tools/item/book-1/encode-m4b" {
				t.Errorf("expected POST /api/tools/item/book-1/encode-m4b, got %s %s", got.Method, got.Path)
			}
			if got.RawQuery != tt.expectedQuery {
				t.Errorf("expected query %q, got %q", tt.expectedQuery, got.RawQuery)
			}
		})
	}
}

func TestEncodeM4bToolErrors(t *testing.T) {
	item := audioItemJSON(audioFileJSON(1, "01.mp3", "mp3", false))
	withoutAudio := audioItemJSON(audioFileJSON(-1, "bonus.mp3", "mp3", true))

	tests := []struct {
		name   string
		item   map[string]interface{}
		params map[string]interface{}
	}{
		{"unknown codec", item, map[string]interface{}{"codec": "mp3"}},
		{"codec that is no string", item, map[string]interface{}{"codec": 5.0}},
		{"bitrate in bit/s", item, map[string]interface{}{"bitrate": 64000.0}},
		{"bitrate with a unit", item, map[string]interface{}{"bitrate": "64k"}},
		{"too many channels", item, map[string]interface{}{"channels": 6.0}},
		{"item without audio", withoutAudio, map[string]interface{}{}},
		{"missing item_id", item, map[string]interface{}{"item_id": ""}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := audioToolsFixtureServer(t, tt.item, false)
			defer recorder.Close()

			tt.params["dry_run"] = false
			if result := callRegisteredTool(t, newMCPServer(), "encode_m4b", audioToolParams(recorder, tt.params)); !result.IsError {
				t.Errorf("expected tool error, got %v", result)
			}
			if len(changeRequests(recorder)) != 0 {
				t.Error("unexpected start of a conversion")
			}
		})
	}
}

func TestCancelM4bEncodeTool(t *testing.T) {
	recorder := audioToolsFixtureServer(t, audioItemJSON(), false)
	defer recorder.Close()

	result := callRegisteredTool(t, newMCPServer(), "cancel_m4b_encode", audioToolParams(recorder, nil))
	if result.IsError {
		t.Fatalf("result returned error: %v", result)
	}
	got, _ := recorder.LastRequest()
	if got.Method != http.MethodDelete || got.Path != "/api/tools/item/book-1/encode-m4b" {
		t.Errorf("expected DELETE /api/tools/item/book-1/encode-m4b, got %s %s", got.Method, got.Path)
	}

	// Audiobookshelf answers 404 for an item without a running conversion
	if result := callRegisteredTool(t, newMCPServer(), "cancel_m4b_encode", audioToolParams(recorder, map[string]interface{}{"item_id": "book-2"})); !result.IsError {
		t.Errorf("expected tool error, got %v", result)
	}
	if result := callRegisteredTool(t, newMCPServer(), "cancel_m4b_encode", audioToolParams(recorder, map[string]interface{}{"item_id": ""})); !result.IsError {
		t.Errorf("expected tool error for a blank item_id, got %v", result)
	}
}

func TestEmbedMetadataTool(t *testing.T) {
	type outcome struct {
		DryRun     bool              `json:"dry_run"`
		Started    bool              `json:"started"`
		AudioFiles int               `json:"audio_files"`
		Metadata   map[string]string `json:"metadata"`
		Cover      bool              `json:"cover"`
		Chapters   int               `json:"chapters"`
		Backup     bool              `json:"backup"`
	}
	severalFiles := audioItemJSON(audioFileJSON(1, "01.mp3", "mp3", false), audioFileJSON(2, "02.mp3", "mp3", false))
	singleFile := audioItemJSON(audioFileJSON(1, "Das Paket.m4b", "aac", false))

	tests := []struct {
		name          string
		item          map[string]interface{}
		params        map[string]interface{}
		want          outcome
		expectedQuery string
	}{
		{"preview", severalFiles, nil, outcome{DryRun: true, AudioFiles: 2, Cover: true}, ""},
		{"preview of a single file shows its chapters", singleFile, nil, outcome{DryRun: true, AudioFiles: 1, Cover: true, Chapters: 2}, ""},
		{"start", severalFiles, map[string]interface{}{"dry_run": false}, outcome{Started: true, AudioFiles: 2, Cover: true}, ""},
		{"start with backup", severalFiles, map[string]interface{}{"dry_run": false, "backup": true}, outcome{Started: true, AudioFiles: 2, Cover: true, Backup: true}, "backup=1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := audioToolsFixtureServer(t, tt.item, false)
			defer recorder.Close()

			result := callRegisteredTool(t, newMCPServer(), "embed_metadata", audioToolParams(recorder, tt.params))
			if result.IsError {
				t.Fatalf("result returned error: %v", result)
			}
			var got outcome
			decodeResultText(t, result, &got)
			tt.want.Metadata = map[string]string{"title": "Das Paket", "artist": "Sebastian Fitzek"}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("unexpected result\n got: %+v\nwant: %+v", got, tt.want)
			}

			changes := changeRequests(recorder)
			if !tt.want.Started {
				if len(changes) != 0 {
					t.Error("a preview must not start the embedding")
				}
				return
			}
			if len(changes) != 1 {
				t.Fatalf("expected one request that starts the embedding, got %d", len(changes))
			}
			if changes[0].Method != http.MethodPost || changes[0].Path != "/api/tools/item/book-1/embed-metadata" {
				t.Errorf("expected POST /api/tools/item/book-1/embed-metadata, got %s %s", changes[0].Method, changes[0].Path)
			}
			if changes[0].RawQuery != tt.expectedQuery {
				t.Errorf("expected query %q, got %q", tt.expectedQuery, changes[0].RawQuery)
			}
		})
	}
}

func TestEmbedMetadataToolErrors(t *testing.T) {
	item := audioItemJSON(audioFileJSON(1, "01.mp3", "mp3", false))

	tests := []struct {
		name        string
		item        map[string]interface{}
		forbidTools bool
		params      map[string]interface{}
	}{
		{"item without audio", audioItemJSON(), false, map[string]interface{}{}},
		{"missing item_id", item, false, map[string]interface{}{"item_id": ""}},
		{"user who is not an admin", item, true, map[string]interface{}{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := audioToolsFixtureServer(t, tt.item, tt.forbidTools)
			defer recorder.Close()

			tt.params["dry_run"] = false
			if result := callRegisteredTool(t, newMCPServer(), "embed_metadata", audioToolParams(recorder, tt.params)); !result.IsError {
				t.Errorf("expected tool error, got %v", result)
			}
			if len(changeRequests(recorder)) != 0 {
				t.Error("unexpected start of the embedding")
			}
		})
	}
}

func TestAudioFileToolsReturnABSErrors(t *testing.T) {
	recorder := audioToolsFixtureServer(t, audioItemJSON(audioFileJSON(1, "01.mp3", "mp3", false)), true)
	defer recorder.Close()

	for _, tool := range []string{"encode_m4b", "cancel_m4b_encode"} {
		t.Run(tool, func(t *testing.T) {
			if result := callRegisteredTool(t, newMCPServer(), tool, audioToolParams(recorder, map[string]interface{}{"dry_run": false})); !result.IsError {
				t.Errorf("expected tool error, got %v", result)
			}
		})
	}
}

func TestTasksTool(t *testing.T) {
	startedAt := time.Now().Add(-90 * time.Second)
	recorder := newRecordingServer(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tasks" || r.URL.RawQuery != "include=queue" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]interface{}{
			"tasks": []interface{}{
				map[string]interface{}{
					"id": "task-1", "action": "encode-m4b", "title": "Encoding M4b",
					"description": `Encoding audiobook "Das Paket" into a single m4b file.`,
					"error":       nil, "isFailed": false, "isFinished": false, "startedAt": startedAt.UnixMilli(),
					"data": map[string]interface{}{
						"libraryItemId":      "book-1",
						"encodeOptions":      map[string]interface{}{"bitrate": "64k", "codec": "aac", "channels": "2"},
						"originalTrackPaths": []string{"/audiobooks/Das Paket/01.mp3"},
						"ffmpeg":             map[string]interface{}{"options": map[string]interface{}{}},
					},
				},
				map[string]interface{}{
					"id": "task-2", "action": "library-scan", "title": `Scanning "Hörbücher" library`,
					"description": nil, "error": nil, "startedAt": startedAt.UnixMilli(),
					"data": map[string]interface{}{"libraryId": "lib-1"},
				},
			},
			"queuedTaskData": map[string]interface{}{
				"embedMetadata": []interface{}{
					map[string]interface{}{"libraryItemId": "book-2", "metadataObject": map[string]interface{}{"title": "Der Insasse"}, "audioFiles": []interface{}{}},
				},
			},
		})
	})
	defer recorder.Close()

	type outcome struct {
		Tasks  []taskSummary `json:"tasks"`
		Queued []queuedEmbed `json:"queued_metadata_embeds"`
	}
	call := func(extra map[string]interface{}) (outcome, string) {
		t.Helper()
		params := map[string]interface{}{"base_url": recorder.URL, "token": "test-token"}
		for k, v := range extra {
			params[k] = v
		}
		result := callRegisteredTool(t, newMCPServer(), "tasks", params)
		if result.IsError {
			t.Fatalf("result returned error: %v", result)
		}
		var got outcome
		decodeResultText(t, result, &got)
		return got, result.Content[0].(mcp.TextContent).Text
	}

	all, text := call(nil)
	if len(all.Tasks) != 2 || len(all.Queued) != 1 {
		t.Fatalf("expected two tasks and one queued book, got %+v", all)
	}
	encode := all.Tasks[0]
	if encode.Action != "encode-m4b" || encode.ItemID != "book-1" || !strings.Contains(encode.Description, "Das Paket") {
		t.Errorf("unexpected conversion task %+v", encode)
	}
	if encode.StartedAt != startedAt.UTC().Format(time.RFC3339) || encode.RunningSec < 90 || encode.RunningSec > 120 {
		t.Errorf("expected a task started %s that runs for about 90 seconds, got %s and %d seconds", startedAt.UTC().Format(time.RFC3339), encode.StartedAt, encode.RunningSec)
	}
	var options map[string]string
	if err := json.Unmarshal(encode.EncodeOptions, &options); err != nil || options["codec"] != "aac" || options["bitrate"] != "64k" {
		t.Errorf("expected the encoder options of the task, got %s", encode.EncodeOptions)
	}
	if scan := all.Tasks[1]; scan.Action != "library-scan" || scan.LibraryID != "lib-1" || scan.ItemID != "" || scan.EncodeOptions != nil {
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

	if running, _ := call(map[string]interface{}{"item_id": "book-1"}); len(running.Tasks) != 1 || running.Tasks[0].ItemID != "book-1" || len(running.Queued) != 0 {
		t.Errorf("expected only the conversion of book-1, got %+v", running)
	}
	if queued, text := call(map[string]interface{}{"item_id": "book-2"}); len(queued.Tasks) != 0 || len(queued.Queued) != 1 || !strings.Contains(text, `"tasks": []`) {
		t.Errorf("expected only the queued book-2 and an empty task list, got %s", text)
	}
}
