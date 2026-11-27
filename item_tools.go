package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
)

// m4bCodecs are the codecs the web client offers for the M4B encoder.
var m4bCodecs = []string{"aac", "copy", "opus"}

// audioSummary describes the audio of a book's files.
type audioSummary struct {
	Codecs      []string `json:"codecs"`
	BitrateKbps int      `json:"bitrate_kbps"`
	Channels    int      `json:"channels"`
}

type m4bEncodeOptions struct {
	Codec       string
	BitrateKbps int
	Channels    int
}

// summarizeAudio returns the codecs the files use, their average bitrate and
// their highest channel count.
func summarizeAudio(files []absAudioFile) audioSummary {
	summary := audioSummary{Codecs: []string{}}
	var bitRate float64
	for _, file := range files {
		if !slices.Contains(summary.Codecs, file.Codec) {
			summary.Codecs = append(summary.Codecs, file.Codec)
		}
		bitRate += file.BitRate
		summary.Channels = max(summary.Channels, file.Channels)
	}
	summary.BitrateKbps = int(math.Round(bitRate / float64(len(files)) / 1000))
	return summary
}

// m4bEncodePreset returns the encoder options the web client preselects: audio
// that is AAC throughout is copied, anything else is encoded as AAC, at the
// lowest of the common bitrates that is not below the files' average and in
// mono or stereo like the files.
func m4bEncodePreset(source audioSummary) m4bEncodeOptions {
	options := m4bEncodeOptions{Codec: "aac", BitrateKbps: 128, Channels: 2}
	if len(source.Codecs) == 1 && source.Codecs[0] == "aac" {
		options.Codec = "copy"
	}
	if source.BitrateKbps > 0 {
		options.BitrateKbps = 192
		for _, bitrate := range []int{32, 64, 128} {
			if bitrate >= source.BitrateKbps {
				options.BitrateKbps = bitrate
				break
			}
		}
	}
	if source.Channels > 0 {
		options.Channels = min(source.Channels, 2)
	}
	return options
}

func handleEncodeM4b(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	baseURL, token, err := getABSConfig(request)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	itemID, err := requireNonBlankString(request, "item_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	book, err := fetchBookItem(ctx, baseURL, token, itemID)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	files := includedAudioFiles(book.Media.AudioFiles)
	if len(files) == 0 {
		return mcp.NewToolResultError("the item has no audio files"), nil
	}

	source := summarizeAudio(files)
	options := m4bEncodePreset(source)
	args := request.GetArguments()
	if _, ok := args["codec"]; ok {
		options.Codec = request.GetString("codec", "")
		if !slices.Contains(m4bCodecs, options.Codec) {
			return mcp.NewToolResultError(`codec must be "aac", "copy" or "opus"`), nil
		}
	}
	if _, ok := args["bitrate"]; ok {
		options.BitrateKbps = request.GetInt("bitrate", 0)
		if options.BitrateKbps < 8 || options.BitrateKbps > 512 {
			return mcp.NewToolResultError("bitrate must be a number between 8 and 512, in kbit/s"), nil
		}
	}
	if _, ok := args["channels"]; ok {
		options.Channels = request.GetInt("channels", 0)
		if options.Channels != 1 && options.Channels != 2 {
			return mcp.NewToolResultError("channels must be 1 or 2"), nil
		}
	}
	dryRun := request.GetBool("dry_run", true)
	_, duration := trackStartOffsets(book.Media.AudioFiles)

	result := map[string]interface{}{
		"item_id":      itemID,
		"title":        book.Media.Metadata.Title,
		"dry_run":      dryRun,
		"started":      false,
		"audio_files":  len(files),
		"duration_sec": math.Round(duration),
		"source":       source,
		"codec":        options.Codec,
		"bitrate_kbps": options.BitrateKbps,
		"channels":     options.Channels,
		"warnings":     []string{fmt.Sprintf("when the conversion has finished, the original audio files are moved to metadata/cache/items/%s on the server and the M4B file takes their place", itemID)},
	}

	if !dryRun {
		query := url.Values{}
		query.Set("codec", options.Codec)
		query.Set("bitrate", strconv.Itoa(options.BitrateKbps)+"k")
		query.Set("channels", strconv.Itoa(options.Channels))
		if _, err := absPOST(ctx, baseURL, token, fmt.Sprintf("/tools/item/%s/encode-m4b?%s", url.PathEscape(itemID), query.Encode()), nil); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		result["started"] = true
	}

	output, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("encode result: %s", err)), nil
	}
	return mcp.NewToolResultText(string(output)), nil
}

func handleCancelM4bEncode(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	baseURL, token, err := getABSConfig(request)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	itemID, err := requireNonBlankString(request, "item_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	if _, err := absDELETE(ctx, baseURL, token, fmt.Sprintf("/tools/item/%s/encode-m4b", url.PathEscape(itemID))); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText("M4B conversion cancelled"), nil
}

func handleEmbedMetadata(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	baseURL, token, err := getABSConfig(request)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	itemID, err := requireNonBlankString(request, "item_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	book, err := fetchBookItem(ctx, baseURL, token, itemID)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	files := includedAudioFiles(book.Media.AudioFiles)
	if len(files) == 0 {
		return mcp.NewToolResultError("the item has no audio files"), nil
	}
	// The tags Audiobookshelf writes into the files
	metadata, err := absGET(ctx, baseURL, token, fmt.Sprintf("/items/%s/metadata-object", url.PathEscape(itemID)))
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	backup := request.GetBool("backup", false)
	dryRun := request.GetBool("dry_run", true)
	// Audiobookshelf writes chapters only into a book that is a single file
	chapters := 0
	if len(files) == 1 {
		chapters = len(book.Media.Chapters)
	}

	result := map[string]interface{}{
		"item_id":     itemID,
		"title":       book.Media.Metadata.Title,
		"dry_run":     dryRun,
		"started":     false,
		"audio_files": len(files),
		"metadata":    json.RawMessage(metadata),
		"cover":       book.Media.CoverPath != "",
		"chapters":    chapters,
		"backup":      backup,
	}

	if !dryRun {
		path := fmt.Sprintf("/tools/item/%s/embed-metadata", url.PathEscape(itemID))
		if backup {
			path += "?backup=1"
		}
		if _, err := absPOST(ctx, baseURL, token, path, nil); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		result["started"] = true
	}

	output, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("encode result: %s", err)), nil
	}
	return mcp.NewToolResultText(string(output)), nil
}

// taskSummary is what the tasks tool keeps of a server task. The task data of
// Audiobookshelf also holds every file path, the chapters and encoder
// internals, which would fill the tool output.
type taskSummary struct {
	Action          string          `json:"action"`
	Title           string          `json:"title"`
	Description     string          `json:"description,omitempty"`
	Error           string          `json:"error,omitempty"`
	ItemID          string          `json:"item_id,omitempty"`
	LibraryID       string          `json:"library_id,omitempty"`
	EncodeOptions   json.RawMessage `json:"encode_options,omitempty"`
	StartedAt       string          `json:"started_at"`
	RunningSec      int             `json:"running_sec"`
	ProgressPercent *float64        `json:"progress_percent,omitempty"`
}

type queuedEmbed struct {
	ItemID string `json:"item_id"`
	Title  string `json:"title"`
}

func handleTasks(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	baseURL, token, err := getABSConfig(request)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	body, err := absGET(ctx, baseURL, token, "/tasks?include=queue")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	var response struct {
		Tasks []struct {
			Action      string `json:"action"`
			Title       string `json:"title"`
			Description string `json:"description"`
			Error       string `json:"error"`
			StartedAt   int64  `json:"startedAt"`
			Data        struct {
				LibraryItemID string          `json:"libraryItemId"`
				LibraryID     string          `json:"libraryId"`
				EncodeOptions json.RawMessage `json:"encodeOptions"`
			} `json:"data"`
		} `json:"tasks"`
		QueuedTaskData struct {
			EmbedMetadata []struct {
				LibraryItemID  string `json:"libraryItemId"`
				MetadataObject struct {
					Title string `json:"title"`
				} `json:"metadataObject"`
			} `json:"embedMetadata"`
		} `json:"queuedTaskData"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("decode tasks: %s", err)), nil
	}

	itemID := request.GetString("item_id", "")
	tasks := []taskSummary{}
	for _, task := range response.Tasks {
		if itemID != "" && task.Data.LibraryItemID != itemID {
			continue
		}
		startedAt := time.UnixMilli(task.StartedAt)
		tasks = append(tasks, taskSummary{
			Action:        task.Action,
			Title:         task.Title,
			Description:   task.Description,
			Error:         task.Error,
			ItemID:        task.Data.LibraryItemID,
			LibraryID:     task.Data.LibraryID,
			EncodeOptions: task.Data.EncodeOptions,
			StartedAt:     startedAt.UTC().Format(time.RFC3339),
			RunningSec:    int(time.Since(startedAt).Seconds()),
		})
	}
	queued := []queuedEmbed{}
	for _, embed := range response.QueuedTaskData.EmbedMetadata {
		if itemID == "" || embed.LibraryItemID == itemID {
			queued = append(queued, queuedEmbed{ItemID: embed.LibraryItemID, Title: embed.MetadataObject.Title})
		}
	}

	result := map[string]interface{}{"queued_metadata_embeds": queued}
	// Audiobookshelf reports progress for conversions and for metadata embedding
	reportsProgress := func(task taskSummary) bool {
		return task.Action == "encode-m4b" || task.Action == "embed-metadata"
	}
	var watched []string
	for _, task := range tasks {
		if reportsProgress(task) {
			watched = append(watched, task.ItemID)
		}
	}
	if len(watched) > 0 {
		progress, err := readTaskProgress(ctx, strings.TrimSuffix(baseURL, "/api"), token, watched)
		if err != nil {
			result["warnings"] = []string{fmt.Sprintf("the progress could not be read: %s", err)}
		}
		for i := range tasks {
			if percent, ok := progress[tasks[i].ItemID]; ok && reportsProgress(tasks[i]) {
				percent = math.Round(percent*10) / 10
				tasks[i].ProgressPercent = &percent
			}
		}
	}
	result["tasks"] = tasks

	output, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("encode result: %s", err)), nil
	}
	return mcp.NewToolResultText(string(output)), nil
}
