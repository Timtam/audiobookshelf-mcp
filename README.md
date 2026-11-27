# Audiobookshelf MCP Server

> **This is a modified fork** of [KebapBoy/audiobookshelf-mcp](https://github.com/KebapBoy/audiobookshelf-mcp), which is a modified fork of [schmidt-software/audiobookshelf-mcp](https://github.com/schmidt-software/audiobookshelf-mcp), itself a modified fork of the original [michaeldvinci/audiobookshelf-mcp](https://github.com/michaeldvinci/audiobookshelf-mcp). It is maintained by [Timtam](https://github.com/Timtam). What each of them changed, with dates, is listed in the [CHANGELOG](CHANGELOG.md).

A Model Context Protocol (MCP) server that provides tools to interact with your [Audiobookshelf](https://www.audiobookshelf.org/) instance. Access your libraries, audiobooks, podcasts, authors, collections, and playlists through AI assistants that support MCP.

## Disclaimer

**USE AT YOUR OWN RISK:** This software is provided "as is" without warranty of any kind. The author is not responsible for any misuse, accidents, data loss, or any other issues that may arise from using this software. Users are solely responsible for ensuring proper configuration and usage of this tool with their Audiobookshelf instance.

---

## Features

- List and retrieve libraries with optional sub-resources (items, authors, series, search, stats, …)
- Get individual items (audiobooks or podcasts), including cover images as MCP image content
- Browse authors (with author images), series, tags, and genres
- Create and manage collections and playlists
- Browse podcasts, fetch RSS feed metadata, parse OPML, and check for new episodes
- Read and update listening progress
- Convert books to M4B, write metadata into audio files, and see what the server is working on
- Inspect users, playback sessions, server status, backups, and filesystem paths
- Run over stdio or the MCP streamable HTTP transport (Docker image included)
- Optionally let every MCP client sign in with the API key of its own Audiobookshelf user (HTTP transport)

## Installation

### Prerequisites

- An Audiobookshelf instance with API access
- An API token from your Audiobookshelf instance

### Build from Source

Build from source or use Docker Compose below to install the server today.

**Prerequisites:**
- Go 1.25.2 or later

```bash
git clone https://github.com/schmidt-software/audiobookshelf-mcp.git
cd audiobookshelf-mcp
go build -o abs-mcp .
```

### Docker Compose

The server can also run as a container that exposes the MCP streamable HTTP transport at `http://localhost:8080/mcp`. See [Running with Docker Compose](#running-with-docker-compose) for setup and configuration.

### Pre-built Releases (once published)

This repository does not currently publish release downloads. Once releases are available, download the appropriate archive for your platform from the [latest release](https://github.com/schmidt-software/audiobookshelf-mcp/releases/latest). Archive names may vary by release.

**Installation steps for future release archives:**

1. Download the appropriate archive for your platform from the releases page
2. Extract the archive, replacing the filename with the archive you downloaded:
   ```bash
   tar -xzf <archive-name>.tar.gz
   ```
3. Move the binary to a location in your PATH (optional but recommended):
   ```bash
   # macOS/Linux
   sudo mv abs-mcp /usr/local/bin/

   # Or to a user directory
   mv abs-mcp ~/.local/bin/
   ```
4. Make it executable (macOS/Linux):
   ```bash
   chmod +x /usr/local/bin/abs-mcp
   ```

## Configuration

The MCP server requires two pieces of configuration:

1. **ABS_BASE_URL** - The server URL of your Audiobookshelf instance, without `/api` (e.g., `https://abs.example.com`, or `https://abs.example.com/abs` when served under a reverse-proxy base path)
2. **ABS_API_KEY** - Your Audiobookshelf API token

### Getting Your API Token

**Audiobookshelf v2.26.0 and later (recommended):**

1. Log into your Audiobookshelf instance as an admin
2. Go to Settings → API Keys
3. Create a new API key, assign it to a user, and copy the key (it is only shown once)

**Older Audiobookshelf versions:**

1. Log into your Audiobookshelf instance
2. Go to Settings → Users → Your User
3. Copy the API token shown for the user

The MCP server can only do what the user behind the key is allowed to do. Some tools (for example `users`, `backups`, `create_backup`, `create_library`, and `filesystem`) require an admin user.

## Usage

### Environment Variables

You can set the configuration using environment variables:

```bash
export ABS_BASE_URL="https://abs.example.com"  # no /api suffix
export ABS_API_KEY="your-api-token-here"
```

Alternatively, you can pass these as parameters when calling tools (see Tool Parameters below).

Transport settings (optional): `MCP_TRANSPORT` (`stdio` by default, `http` for the streamable HTTP transport), `MCP_ADDR` (listen address for `http`, default `:8080`), and `MCP_ENDPOINT` (endpoint path for `http`, default `/mcp`).

### Setting Up with Witsy

[Witsy](https://github.com/nbonamy/witsy) is a desktop AI assistant that supports MCP servers. Here's how to set it up:

1. Open Witsy and go to Settings (⚙️ icon)
2. Navigate to the MCP section
3. Add a new server with the following configuration:

![Witsy MCP Configuration](_res/witsy.png)

**Configuration details:**
- **Type**: `stdio`
- **Label**: `abs-mcp` (or any name you prefer)
- **Command**: `/path/to/abs-mcp` (use the "Pick" button to select your compiled binary)
- **Arguments**: (leave empty)
- **Working Directory**: Any directory (e.g., `/Users/yourname/Downloads`)
- **Environment Variables**:
  - `ABS_BASE_URL` = `https://example.library.abs` (your Audiobookshelf URL, without `/api`)
  - `ABS_API_KEY` = `IM_A_LONG_STRING` (your API token)

4. Click "Save" to add the server
5. The server will now be available in your Witsy conversations!

### Setting Up with Claude Desktop

Add this to your Claude Desktop configuration file:

**macOS**: `~/Library/Application Support/Claude/claude_desktop_config.json`
**Windows**: `%APPDATA%\Claude\claude_desktop_config.json`

```json
{
  "mcpServers": {
    "audiobookshelf": {
      "command": "/path/to/abs-mcp",
      "env": {
        "ABS_BASE_URL": "https://abs.example.com",
        "ABS_API_KEY": "your-api-token-here"
      }
    }
  }
}
```

## Running with Docker Compose

The repository ships a `Dockerfile` and a `docker-compose.yml` that run the server with the MCP **streamable HTTP** transport instead of stdio. Use this to run the server permanently, for example next to your Audiobookshelf instance, and connect MCP clients over HTTP.

### Prerequisites

- Docker with the Compose plugin (`docker compose`)
- An Audiobookshelf URL that is reachable **from inside the container** (see [Reaching Audiobookshelf from the container](#reaching-audiobookshelf-from-the-container))
- An Audiobookshelf API key (see [Getting Your API Token](#getting-your-api-token))

### Quick Start

```bash
git clone https://github.com/schmidt-software/audiobookshelf-mcp.git
cd audiobookshelf-mcp
cp .env.example .env
# edit .env and set ABS_BASE_URL and ABS_API_KEY
docker compose up -d --build
```

Check that the server is running:

```bash
docker compose ps
docker compose logs abs-mcp   # should print: Listening on :8080/mcp
```

The MCP endpoint is now available at `http://localhost:8080/mcp`.

### Building without a Checkout

`Dockerfile.fork` downloads the source from GitHub while it builds, so Docker can build it from its link and no clone of this repository is needed. In a Compose file of your own:

```yaml
services:
  abs-mcp:
    build: https://raw.githubusercontent.com/Timtam/audiobookshelf-mcp/main/Dockerfile.fork
    image: audiobookshelf-mcp:latest
    restart: unless-stopped
    environment:
      ABS_BASE_URL: https://abs.example.com
      ABS_API_KEY: your-api-token-here
    ports:
      - "8080:8080"
```

`docker compose up -d --build` builds it and later picks up new commits. Another branch, tag or commit is chosen with the build argument `MCP_REF`.

### Environment Variables

Compose reads these variables from the `.env` file next to `docker-compose.yml` (the file is ignored by git):

| Variable | Required | Default | Description |
|---|---|---|---|
| `ABS_BASE_URL` | yes | – | Audiobookshelf server URL without `/api`, as seen from the container |
| `ABS_API_KEY` | yes, unless `MCP_AUTH=oauth` | – | Audiobookshelf API key |
| `MCP_PORT` | no | `8080` | Host port that publishes the MCP endpoint |

For `MCP_AUTH`, `MCP_PUBLIC_URL` and `MCP_AUTH_SECRET` see [Signing In with an API Key per User](#signing-in-with-an-api-key-per-user).

If a required variable is missing, `docker compose` refuses to start, for example: `required variable ABS_BASE_URL is missing a value: set ABS_BASE_URL`.

The image sets `MCP_TRANSPORT=http` and `MCP_ADDR=:8080`. The endpoint path can be changed with `MCP_ENDPOINT` (default `/mcp`); see [Customizing the setup](#customizing-the-setup).

### Reaching Audiobookshelf from the Container

`localhost` inside the container refers to the container itself, not to your host. Choose `ABS_BASE_URL` depending on where Audiobookshelf runs:

- **Remote server or reverse proxy:** use its public URL, e.g. `https://abs.example.com`.
- **Directly on the Docker host:** with Docker Desktop (macOS/Windows) use `http://host.docker.internal:<port>`. On Linux, additionally map that name to the host in a `docker-compose.override.yml`:

  ```yaml
  services:
    abs-mcp:
      extra_hosts:
        - "host.docker.internal:host-gateway"
  ```

- **Audiobookshelf in another Docker container:** attach `abs-mcp` to the Docker network of the Audiobookshelf container and use its container name, e.g. `ABS_BASE_URL=http://audiobookshelf:80` (use the port Audiobookshelf listens on *inside* its container). Find the network name with `docker network ls`, then add a `docker-compose.override.yml`:

  ```yaml
  services:
    abs-mcp:
      networks:
        - audiobookshelf
  networks:
    audiobookshelf:
      external: true
      name: audiobookshelf_default   # name of the existing network
  ```

### Customizing the Setup

Docker Compose automatically merges a `docker-compose.override.yml` placed next to `docker-compose.yml`, so you can adapt the setup without editing the tracked file. For example, to publish the endpoint on localhost only and serve it under a different path:

```yaml
services:
  abs-mcp:
    environment:
      MCP_ENDPOINT: /audiobookshelf/mcp
    ports: !override
      - "127.0.0.1:${MCP_PORT:-8080}:8080"
```

The `!override` tag replaces the published ports instead of adding to them and requires Docker Compose v2.24.4 or later.

After changing the configuration, apply it with `docker compose up -d`.

> **Security:** Unless you turn on [the sign-in](#signing-in-with-an-api-key-per-user), the HTTP endpoint has no authentication of its own. Anyone who can reach it can call every tool with the permissions of the configured `ABS_API_KEY`. The default `docker-compose.yml` publishes the port on all host interfaces. Do not expose it to untrusted networks; bind it to localhost as shown above or put it behind an authenticating reverse proxy.

### Connecting MCP Clients

Point clients that support the streamable HTTP transport at the endpoint URL:

```json
{
  "mcpServers": {
    "audiobookshelf": {
      "url": "http://localhost:8080/mcp"
    }
  }
}
```

The exact configuration format depends on the client. Clients that only support stdio need a stdio-to-HTTP bridge, or can use the native binary as described in [Usage](#usage) instead.

To check the endpoint manually, send an MCP `initialize` request; the server answers with HTTP 200:

```bash
curl -i http://localhost:8080/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"curl","version":"1.0"}}}'
```

### Signing In with an API Key per User

By default every client of the HTTP endpoint acts as the one user behind `ABS_API_KEY`. With `MCP_AUTH=oauth` each MCP client signs in on its own: when it connects, the server sends its user to a page that asks for an Audiobookshelf API key. The client then sees and does what the user behind that key is allowed to, with that user's playlists and progress. Use this to share one server with several people.

| Variable | Required | Default | Description |
|---|---|---|---|
| `MCP_AUTH` | no | `none` | `oauth` turns the sign-in on. It requires `MCP_TRANSPORT=http`. |
| `MCP_PUBLIC_URL` | with `oauth` | – | The address clients reach this server at, without a path, e.g. `https://abs-mcp.example.com` |
| `MCP_AUTH_SECRET` | no | random | At least 32 characters that seal the tokens, for example from `openssl rand -base64 32`. Without it everybody has to sign in again after a restart. |

`ABS_BASE_URL` stays required and `ABS_API_KEY` is not used. Put the server behind a reverse proxy that serves `MCP_PUBLIC_URL` over HTTPS, because the API key is typed into the sign-in page and travels inside the tokens.

How it works for a user:

1. An administrator creates an API key for the user in Audiobookshelf (Settings → API Keys).
2. The user adds `https://abs-mcp.example.com/mcp` to an MCP client that supports OAuth, such as Claude.
3. The client opens the sign-in page, the user pastes the API key, and the client is connected.

Things to know:

- The server is its own OAuth 2.1 authorization server for this (metadata, dynamic client registration, authorization code with PKCE, refresh tokens) and stores nothing. Tokens contain the API key, sealed with `MCP_AUTH_SECRET`.
- An access token is valid for one hour and is renewed with a refresh token for up to 90 days. Deleting the API key in Audiobookshelf ends the sign-in with the next renewal; changing `MCP_AUTH_SECRET` ends all of them at once.
- The tools do not take `base_url` and `token` parameters in this mode.
- The sign-in page names the client and the address the browser returns to. Only enter a key when you started the sign-in yourself.

### Updating and Stopping

```bash
git pull
docker compose up -d --build   # rebuild and restart with the latest code

docker compose down            # stop and remove the container
```

## Available Tools

### Libraries

- **libraries** - List all libraries
- **library** - Get a single library by ID, or fetch specific library sub-resources:
  - `items=true` - Get all items in the library
  - `authors=true` - Get all authors in the library
  - `series=true` - Get all series in the library
  - `collections=true` - Get all collections in the library
  - `playlists=true` - Get all playlists in the library
  - `personalized=true` - Get personalized view for the library
  - `filterdata=true` - Get filter data for the library
  - `stats=true` - Get library statistics
  - `search=true` + `query=<text>` - Search library items
  - Optional with search: `limit=<number>` - Limit the number of search results
  - `episode-downloads=true` - Get episode downloads for the library
  - `recent-episodes=true` - Get recent episodes for the library
- **create_library** - Create a new library
  - Required: `name`, `folders` (comma-separated paths), `media_type` (book or podcast)
  - Optional: `icon`, `provider`

### Items

- **item** - Get a single item (audiobook or podcast) by ID, or fetch specific item sub-resources:
  - `cover=true` - Get the cover image for the item as MCP image content
  - `tone-object=true` - Get the tone object for the item

### Authors

- **author** - Get a single author by ID
- **author_image** - Get an author's image by ID as MCP image content

### Series, Tags, and Genres

- **series** - Get a single series by ID
  - Required: `series_id`
- **tags** - List all tags
- **genres** - List all genres

### Collections

- **collections** - List all collections
- **collection** - Get a single collection by ID
- **create_collection** - Create a new collection
  - Required: `library_id`, `name`
  - Optional: `description`
- **add_to_collection** - Add a book to an existing collection
  - Required: `collection_id`, `book_id`

### Playlists

- **playlists** - List all playlists
- **playlist** - Get a single playlist by ID
- **create_playlist** - Create a new playlist
  - Required: `library_id`, `name`
  - Optional: `description`
- **add_to_playlist** - Add an item to an existing playlist
  - Required: `playlist_id`, `item_id`
  - Optional: `episode_id` (for podcast episodes)

### User

- **authorize** - Get authorized user and server information
- **me** - Get authenticated user information, or fetch specific user sub-resources:
  - `listening-sessions=true` - Get listening sessions for the user
  - `listening-stats=true` - Get listening statistics for the user
  - `items-in-progress=true` - Get items currently in progress for the user
  - `progress_item_id=<id>` - Get progress for a specific library item
  - `progress_item_id=<id>` + `progress_episode_id=<id>` - Get progress for a specific episode

### Users

- **users** - List all users
- **users_online** - List currently online users
- **user** - Get a single user by ID, or fetch specific user sub-resources:
  - Required: `user_id`
  - `listening-sessions=true` - Get listening sessions for the user
  - `listening-stats=true` - Get listening statistics for the user

### Sessions

- **sessions** - List all playback sessions
- **session** - Get a single playback session by ID

### Podcasts

- **podcasts** - List podcast library items, fetch feed metadata, or parse OPML text:
  - `library_id=<id>` - Required for listing podcasts; lists items from a podcast library
  - `feed=true`, `rss_feed=<url>` - Fetch podcast RSS feed metadata
  - `opml=true`, `opml_text=<xml>` - Parse OPML text for feed URLs
- **podcast** - Get a podcast library item by ID, or fetch podcast sub-resources:
  - Required: `podcast_id` (the podcast library item ID)
  - `downloads=true` - Get downloads for the podcast
  - `search-episode=true` + `title=<text>` - Search for episodes in the podcast
  - `episode_id=<id>` - Get a specific episode by ID
- **check_podcast_episodes** - Check for new episodes for a podcast
  - Required: `podcast_id` (the podcast library item ID)
  - Optional: `limit` (maximum number of new episodes to download; Audiobookshelf defaults to 3)

### Progress Tracking

- **update_progress** - Update listening progress for a media item
  - Required: `item_id`, `progress` (in seconds)
  - Optional: `duration` (in seconds), `is_finished` (boolean; sends true or false when provided), `episode_id` (for podcasts)

### Item Metadata

- **update_item_media** - Update the metadata of a library item. Only supplied fields are changed; an empty string or array clears a field
  - Required: `item_id`
  - Optional: `title`, `subtitle`, `description`, `publisher`, `language`, `isbn`, `asin`, `published_year`, `published_date`, `explicit` (boolean), `abridged` (boolean), `authors`, `narrators`, `genres`, `tags` (arrays of strings), `series` (array of objects with `name` and optional `sequence`)
  - At least one metadata field is required
- **batch_update_items** - Update the metadata of several library items in one request
  - Required: `updates` (array of objects, each with `item_id` plus the same fields as `update_item_media`)
- **match_item** - Match a library item against a metadata provider and apply the result. Like `update_item_media`, it returns a summary (metadata with long texts shortened, plus file and chapter counts) instead of the whole item
  - Required: `item_id`
  - Optional: `provider` (for example `audible.de`; Audiobookshelf falls back to Google Books when omitted), `title`, `author`, `isbn`, `asin`, `override_details` (boolean; overwrite metadata fields that already have a value, otherwise only empty ones are filled), `override_cover` (boolean; replace the existing cover with the provider's, otherwise only a missing cover is set). When both are omitted, Audiobookshelf follows its server setting for preferring matched metadata
- **search_books** - Search a metadata provider and return every match with all fields it offers (title, subtitle, author, narrator, series, genres, description, publisher, year, language, ASIN, ISBN, cover URL and more) without changing anything. Use it to judge the matches before saving values with `update_item_media`
  - Required: `title`, or `item_id` to search with the item's own title and author
  - Optional: `author`, `provider` (for example `audible.de`; Audiobookshelf falls back to Google Books when omitted)
- **set_item_cover** - Set the cover of a library item from an image URL, for example the cover URL of a `search_books` result
- **update_author** - Update an author's name, description or Audible ASIN; only the passed fields change
- **set_author_image** - Set the portrait of an author from an image URL
  - Required: `item_id`, `url` (http or https)
  - Needs a user with upload permission. `match_item` with `override_cover` does not, because the server downloads the cover itself
- **compare_covers** - Compare the current cover of an item, in its original size, with candidate images by resolution and file size, to decide whether a provider's cover is better
  - Required: `item_id`, `urls` (one to ten image URLs, for example the cover URLs of `search_books` results)
  - A candidate counts as better when it has at least 10% more pixels than the current cover; the result names the largest one as `best`. Dimensions are read for JPEG, PNG and GIF. Candidates must be public http or https addresses, loopback, private and link-local addresses are refused
- **delete_item** - Delete a library item
  - Required: `item_id`, `confirm` (must be `true`)
  - Optional: `hard` (boolean; also deletes the item's files from disk and cannot be undone). Without it only the database entry is removed, and a rescan can add the item again while its files remain

These tools modify data, so the API key needs a user with update (and for `delete_item` delete) permission.

### Chapters and Tracks

- **search_chapters** - Look up the chapters of an Audible audiobook
  - Required: `asin`
  - Optional: `region` (for example `de`, `us`, `uk`; Audiobookshelf defaults to `us`)
- **update_item_chapters** - Replace the chapters of a library item
  - Required: `item_id`, `chapters` (array of objects with `title`, `start` and `end` in seconds)
- **apply_audible_chapters** - Apply Audible chapters to a library item. Runs as a preview unless `dry_run` is `false`
  - Required: `item_id`
  - Optional: `mode` (`titles` keeps the existing chapter times and only takes the titles by position, which suits audio files that are already split by chapter; `full` replaces the chapters with the Audible times; `tracks` makes one chapter per audio file and names it after the Audible chapter at the same position, which needs as many files as chapters and reports tracks that differ much from their chapter), `asin` (defaults to the item's ASIN), `region`, `remove_branding` (remove the Audible intro and outro from the chapter times; when omitted, both variants are compared against the audio file boundaries and the one that lines up better is used, and the result reports the choice as `branding_removed`), `snap_tolerance_sec` (in `full` mode, move chapter starts within this many seconds of an audio file boundary onto that boundary so a chapter does not begin with the end of the previous file; default `15`, `0` disables; chapters in the middle of a file follow the shift of the nearest chapter that snapped, which covers a constant offset or a slow drift between the recording and Audible), `stretch_to_audio` (in `full` mode, scale the Audible times so the Audible runtime matches the audio length, for recordings that run slightly faster or slower than Audible and have no file boundaries to measure the offset; the result is an estimate), `allow_count_mismatch` (in `titles` mode, rename by position even if the chapter counts differ), `dry_run` (default `true`)
  - In `full` mode, if at least half of the chapters start on file boundaries that are shifted against Audible by a changing offset (for example when the recording lacks a passage Audible has), the offset is estimated with a running median and applied (this works for offsets below half the length of a file); `audible_start` then shows the original time. Chapters that do not fit are left alone
  - The result lists old and new titles, times and any chapter that was moved, and warns when the Audible runtime differs from the audio by more than a few seconds, which usually means a different edition
- **reorder_tracks** - Sort or reorder the audio tracks of a library item. Runs as a preview unless `dry_run` is `false`. Chapters are not changed
  - Required: `item_id`, and at least one of the options below
  - Optional: `sort_by` (`filename` in natural order so 2 comes before 10, `track_tag` for disc and track number from the audio tags, `filename_number` for numbers found in the file name), `reverse`, `order` (file names or inodes to put first, in this order), `exclude` and `include` (file names or inodes to take out of or back into playback), `dry_run` (default `true`)

### Audio Files

- **encode_m4b** - Convert a book into a single M4B file: its audio files are merged, and its metadata, cover and chapters are written into the file. Runs as a preview unless `dry_run` is `false`, then as a background task on the server
  - Required: `item_id`
  - Optional: `codec` (`aac`, `opus` or `copy`, which keeps the audio as it is and suits files that already hold AAC audio), `bitrate` (in kbit/s), `channels` (`1` or `2`), `dry_run` (default `true`)
  - Without options the tool picks what the web client preselects: `copy` if every file is AAC, otherwise `aac` at the lowest of 32, 64, 128 and 192 kbit/s that is not below the average bitrate of the files, in mono or stereo like the files. The result shows the choice next to the codecs, bitrate and channels of the files
  - When the task has finished, the original audio files are moved to the server's item cache (`metadata/cache/items/<item id>`) and the M4B file takes their place
- **cancel_m4b_encode** - Cancel the running M4B conversion of a book. Its audio files stay as they were
  - Required: `item_id`
- **embed_metadata** - Write the metadata and cover of a book into the tags of its audio files, and its chapters if the book is a single file. The audio itself is not encoded again. Runs as a preview unless `dry_run` is `false`, then as a background task on the server, which works on one book at a time and queues the others
  - Required: `item_id`
  - Optional: `backup` (copy the audio files to the server's item cache before they are changed; default `false`), `dry_run` (default `true`)
  - The result shows the tags that are written
- **tasks** - List what the server is working on, such as M4B conversions, metadata embedding, library scans and podcast downloads, and the books that wait for their metadata to be embedded
  - Optional: `item_id` (only what concerns this item)
  - Each task is cut down to its action, title, description, item, start and running time, and for a conversion its encoder options. Conversions and embedding also have their progress in percent (`progress_percent`). Audiobookshelf reports it only as live events and only to admins, so the tool listens to these events for up to three seconds. A task disappears once it has finished, failed or been cancelled; the item shows the result after its library has been scanned again, which Audiobookshelf does by itself within seconds for a watched library

`encode_m4b`, `cancel_m4b_encode` and `embed_metadata` need an admin user.

### Backups

- **backups** - List all server backups
- **create_backup** - Create a server backup

### Server

- **ping** - Simple health check (`GET /ping`)
- **healthcheck** - Server health verification (`GET /healthcheck`)
- **status** - Server initialization status and configuration (`GET /status`)
- **filesystem** - List filesystem paths available to the server

## Tool Parameters

All tools accept optional `base_url` and `token` parameters that override the environment variables. Use the Audiobookshelf server URL without `/api`; a reverse-proxy base path such as `/abs` is supported:

```json
{
  "base_url": "https://abs.example.com",
  "token": "your-api-token-here"
}
```

This is useful if you need to access multiple Audiobookshelf instances or prefer not to use environment variables.

With `MCP_AUTH=oauth` these parameters are not offered: every client uses the server from `ABS_BASE_URL` and the API key its user signed in with.

## Example Queries

Once configured, you can ask your AI assistant questions like:

**Reading and browsing:**
- "Show me all my audiobook libraries"
- "What items are in my Fiction library?"
- "Get details about the author with ID abc123"
- "List all my playlists"
- "What's in my Currently Reading collection?"

**Creating and managing:**
- "Create a new collection called 'Summer Reads' in my library"
- "Add this book to my 'Currently Reading' collection"
- "Create a new playlist for my favorite sci-fi audiobooks"
- "Check for new podcast episodes"
- "Update my progress to 45 minutes on this audiobook"
- "Create a backup of my server"
- "Convert this audiobook into a single M4B file and tell me when it is done"
- "Write the metadata into the audio files of this book"

The AI assistant will use the appropriate MCP tools to fetch information and manage your Audiobookshelf instance.

## Development

### Project Structure

- `main.go` - Server implementation: Audiobookshelf HTTP helpers (`absGET`, `absPOST`, `absPATCH`, …), handler factories, tool definitions in `newMCPServer()`, and transport selection in `main()`
- `auth.go` - Optional sign-in for the HTTP transport (`MCP_AUTH=oauth`): the OAuth endpoints and the page that asks for the API key
- `item_chapters.go` - Chapter lookup and the Audible chapter logic (branding removal, snapping to file boundaries)
- `item_tracks.go` - Track sorting and reordering
- `item_tools.go` - M4B conversion, metadata embedding and the task list
- `task_progress.go` - Reads the progress of running tasks from the events of Audiobookshelf (Socket.IO over HTTP long-polling)
- `item_search.go`, `item_cover.go` - Provider search without applying, and cover setting and comparison
- `*_test.go` - Tests against mock Audiobookshelf servers (`httptest`), including tests that call tools through the registered MCP server
- `Dockerfile`, `docker-compose.yml`, `.env.example` - Container image and Compose setup for the HTTP transport
- `Dockerfile.fork` - Builds the same image from the repository on GitHub, without a checkout
- `.github/workflows/main.yaml` - CI: runs tests and builds on pushes to `main` and on pull requests; publishes releases via GoReleaser on `v*` tags

### Running Tests

```bash
go vet ./...
go test ./...
```

### Adding New Tools

To add a new tool:

1. Define the tool options in `newMCPServer()` using `mcp.NewTool()`
2. Add authentication parameters with `withABSAuth()`
3. Register the tool with `s.AddTool()`
4. Use helper functions like `createSimpleGETHandler()`, `createGETByIDHandler()`, `createGETByIDWithSubResourceHandler()`, or `createSimplePOSTHandler()`
5. Add tests that call the registered tool (see `callRegisteredTool()` and `newRecordingServer()` in `main_test.go`) and document the tool in this README

## License

GNU General Public License v3.0 — see [LICENSE](LICENSE).

## Contributing

Contributions are welcome! Please open an issue or submit a pull request.

## Support

For issues related to:
- This MCP server: Open an issue in this repository
- Audiobookshelf: Visit [audiobookshelf.org](https://www.audiobookshelf.org/)
- MCP Protocol: See [modelcontextprotocol.io](https://modelcontextprotocol.io/)
