# TGFileBot

[English](READMEEn.md) | [中文](README.md)

TGFileBot is an open-source project that deeply integrates a TeleBot and a UserBot, designed to provide high-performance direct link extraction for files, media chunk streaming, and comprehensive remote bot management features.

> ⚠️ **Important Note**: This project uses a modified version of the [gogramN](https://github.com/lm317379829/gogramN) library.

**⭐ Project Features**: Adopts a production-level concurrent architecture, supports advanced features such as HTTP Range chunk streaming, automatic reference refreshing, and multi-level cache optimization.

## Core Features

- **🚀 High-performance Streaming**: Based on coroutine concurrent chunk download technology, it supports HTTP Range requests, enabling drag-and-play video streaming in browsers or players.
- **🔗 Smart Link Extraction**: Supports converting Telegram messages (images, documents, videos, audios) directly into HTTP(s) direct links. Supports parsing links from private and public channels.
- **🤖 Dual-mode Bot Management**: Remotely manage the UserBot's lifecycle (login, settings, whitelist, etc.) by sending commands via the Bot client, without needing to operate the server console.
- **🛡️ Comprehensive Access Control**: Supports multi-administrator mechanisms and a whitelist system, with all sensitive features protected by permissions.
- **🔑 Flexible Authentication**: Protects direct links via password (key) or dynamic hash to prevent link abuse.
- **♻️ Auto Reference Refreshing**: Re-fetches messages when Telegram resource references expire (`FILE_REFERENCE_EXPIRED`) and attempts to continue downloading within retry and timeout limits when the media identity matches.
- **📝 Pseudo-static and Playback Optimization**: Offers pseudo-static links in the format `/stream/{mid}/{filename}` to optimize media file recognition and loading experience.
- **🔍 Channel Search and Listing**: Supports concurrent full-text search, paginated browsing, and media group extraction across multiple channels.
- **💾 Multi-level Cache Optimization**: Reuses message-query results, head/tail chunks and peer-resolution results within capacity and freshness rules to reduce API calls.

## Deployment

### 1. Get API ID and API Hash

Visit [my.telegram.org](https://my.telegram.org/) to log in to your Telegram account, create a new application to obtain the `App ID` and `App Hash`.

### 2. Get Bot Token

Search for `@BotFather` in Telegram, create a new Bot, and obtain the `Bot Token`.

### 3. Configure `config.json`

Create a `config.json` file in the program's running directory or the specified directory (refer to `files/config.json.example`).

```json
{
  "port": 8080,
  "id": 123456789,
  "hash": "your_api_hash_here",
  "site": "https://example.com",
  "proxy": "",
  "botToken": "123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefg",
  "userID": 987654321,
  "password": "your_optional_password",
  "dc": 0,
  "workers": 2,
  "maxSize": 33554432,
  "channelID": 0,
  "adminIDs": [987654321],
  "whiteIDs": [987654321],
  "channels": [],
  "rules": [],
  "debug": false
}
```

**Full Parameter Description**:

| Parameter | Type | Required | Default | Description |
|------|------|------|--------|------|
| `port` | Integer | No | 8080 | HTTP service listening port |
| `id` | Integer | Yes | - | Telegram API ID (from my.telegram.org) |
| `hash` | String | Yes | - | Telegram API Hash (from my.telegram.org) |
| `site` | String | No | Empty | May be empty; when non-empty, startup requires an `http://` or `https://` prefix; reverse-proxy base for direct links |
| `botToken` | String | Yes | - | Bot Token (from @BotFather) |
| `proxy` | String | No | Empty | Proxy server address (supports SOCKS, HTTP, MTProxy, TG protocols) for connecting to Telegram |
| `userID` | Integer | Yes | - | Main administrator's Telegram User ID (account corresponding to the UserBot) |
| `password` | String | No | Empty | API access password (if set, all API calls require authentication) |
| `disableLegacyHash` | Boolean | No | false | Accept only signed tokens or key passwords when true; enable after migration |
| `dc` | Integer | No | 0 | Telegram Data Center ID (1-5, 0 means auto-select; can be specified if connection issues arise) |
| `workers` | Integer | No | 2 | Concurrent download workers, range 1-4; larger configured values are capped at 4 |
| `maxSize` | Integer | No | 32MB | Per-stream head/tail cache-window budget in bytes; also affects chunk-queue capacity. Each side is capped at 8 MiB; this is not a process-memory limit |
| `channelID` | Integer | No | 0 | Bound default Channel ID (`cid` parameter can be omitted in API) |
| `adminIDs` | Array | No | [] | List of secondary administrator IDs (has most permissions, excluding login permission) |
| `whiteIDs` | Array | No | [] | List of whitelist IDs (can only use basic features) |
| `channels` | Array | No | [] | Search channel alias list (added via `/add` command) |
| `rules` | Array | No | [] | Regex filter rules list (used to filter group messages) |
| `debug` | Boolean | No | false | Debug mode (enables detailed log output) |

**Loading and saving:** When `config.json` is loaded, JSON field names are case-insensitive and unknown fields are ignored. JSON members follow the input order and Go `encoding/json` type rules; avoid duplicate fields. For type-compatible non-`null` scalar values, a later value replaces the earlier value; `null` does not clear an existing non-pointer scalar field. Malformed JSON or field types incompatible with the configuration fields cause loading to fail. Defaults are applied in memory only; loading does not rewrite the file. If `port` is omitted, its loaded value is 0. Startup then changes 0 to 8080 in memory only; the configured port may be 0–65535, while negative values or values above 65535 fail loading. The file is not updated for the default port. A missing or zero `userID` fails loading; the current load and startup required-parameter checks do not reject negative values, so enter a valid positive Telegram user ID. `workers` values less than or equal to 0 fall back to 2, and values above 4 are capped at 4. `maxSize` values less than or equal to 0 fall back to 32 MiB. Saving writes only defined fields, so previously ignored unknown fields are removed on the next save.

**Runtime configuration updates:** `refreshConf` clones the configuration, including the `channels`, `adminIDs`, `whiteIDs`, and `rules` slices, saves it, then publishes the in-memory snapshot and rebuilds the access indexes. Persistence and publication happen in sequence: reads still see the old snapshot until publication, while the disk may already contain the new configuration. A save failure returns an error without publishing a new snapshot or indexes. In the synthetic failure cases for this audit, the old file remained unchanged and temporary files were cleaned up. File persistence and in-memory publication do not form a cross-platform or power-loss transaction.

### 4. Command Line Arguments

The program supports the following command line arguments:

```bash
go run . [options]
```

| Argument | Description |
|------|------|
| `-files <path>` | Specifies the directory for configuration files, session files, and cache (defaults to `files`) |
| `-log <path>` | Specifies the log file path (defaults to an empty string, meaning no file logging; when set, logs are written to both console and file) |
| `-version`, `-v` | Prints the version and exits when parsing succeeds and the final version flag value is true |
| `-h`, `-help` | Writes help to standard error and exits; `--help` is also accepted |

`-files` and `-log` accept relative or absolute paths. Relative paths are resolved from the process working directory, not the executable's directory. `-files` points to the directory containing `config.json`, session files, and cache. Paths are cleaned, but the program does not create missing parent directories for `-log`.

With no `-log` value, no file logger is opened. When set, the program creates or opens the log file in append mode and writes logs to both standard output and the file. If the path cannot be opened, the program reports the error and continues initialization with the existing logger. Configuration loading can still fail startup; if a log file was opened during failed initialization, it is closed and the previous logger output is restored. After successful initialization, the startup flow also closes the log file when it exits. If configuration loading or the BotToken format check fails, the final initialization-failure message goes to standard error after the logger is restored, so it is not appended to the closed log file.

After successful argument parsing, a final true value for `-version` or `-v` prints the version to standard output before configuration and log initialization. It does not read `config.json` or create configuration or log directories/files, even when `-files` and `-log` are also supplied. `--version` is also accepted. Parsing comes first: `-v -h` displays help, while `-v -unknown` reports an argument error.

Arguments follow Go's `flag` rules, with case-sensitive names. The first positional argument, a standalone `-`, or `--` stops parsing; later arguments are not processed, so put options before positional arguments. Set Boolean values with an equals sign, such as `-v=false`; `-v false` enables version mode and treats `false` as a positional argument. `-v` and `-version` share one value, so the last parsed setting wins: `-version -v=false` continues initialization. String values for `-files` and `-log` may follow a space or an equals sign. The next argument after a space is consumed as the path even if it looks like a flag; `-files -v` does not enable version mode.

The following exit results apply when running the compiled executable directly. The uncaught-panic row describes Go's default runtime behavior; with `go run`, the outer Go command also handles the child process's failure status.

| Condition | Exit code | Output |
|------|-----------|--------|
| A help argument is reached during parsing | 0 | Help on standard error; no configuration or log initialization |
| Parsing succeeds and the final version flag is true | 0 | Version on standard output; no configuration or log initialization |
| Unknown flag, missing string value, or invalid Boolean value | 2 | Diagnostic and help on standard error; no configuration or log initialization |
| Configuration loading or BotToken format check fails | 1 | Final initialization-failure diagnostic on standard error |
| Loaded configuration fails startup validation, such as missing required credentials | 2 | Uncaught panic and stack on standard error; validation logging follows `-log` |

### 5. Running the Project

#### Run Locally

**Run the compiled executable directly (Recommended)**
Go to the [Releases](https://github.com/lm317379829/TGFileBot/releases) page, download the executable file for your system, extract it, and run it directly.

**Compile and run from source**

Source builds require the patched `gogramN` checkout next to this repository (`../gogramN`); its module remains `github.com/xAmarnath/gogram`. Do not use the old fork or unpatched upstream.

CI checks out the latest default branch of [lm317379829/gogramN](https://github.com/lm317379829/gogramN) into `_deps/gogramN` and uses it through a local module replacement. No extra library revision variable is required. Push dependency fixes to that repository before CI can use them.

```bash
# Install dependencies
go mod tidy

# Run the program (default config file location: ./files/config.json)
go run .

# Or specify the file directory and log path
go run . -files ./files -log ./files/log.log

# Check version
go run . -v
```

#### Docker Deployment

Pre-built Docker images are provided: `lm317379829/tgfilebot`.

**Method 1: Using Docker CLI**

Pull the image and run directly:

```bash
docker run -d --name tgfilebot \
  --restart unless-stopped \
  -p 8080:8080 \
  -v $(pwd)/files:/app/files \
  lm317379829/tgfilebot
```

**Method 2: Using Docker Compose (Recommended)**

On the server, save this configuration as `dockerCompose.yml`.

```yml
version: '3.8'
services:
  tgfilebot:
    image: lm317379829/tgfilebot:latest
    container_name: tgfilebot
    restart: unless-stopped
    ports:
      - "8080:8080"
    volumes:
      - ./files:/app/files
```

```bash
# Start service
docker compose -f dockerCompose.yml up -d

# View logs
docker logs -f tgfilebot

# Stop container
docker stop tgfilebot
```

## Usage

### Bot Management Commands

Send the following commands to the Bot via Telegram for management (commands will be automatically deleted after 1 minute):

| Command | Description | Permission | Example |
|------|------|------|------|
| `/start` | View UserBot's current login status | Whitelist | `/start` |
| `/qr` | **Recommended** Generate login QR code; scan with phone to log in UserBot | SuperAdmin | `/qr` |
| `/phone <Phone Number>` | Initiate phone number login process | SuperAdmin | `/phone +8613800138000` |
| `/code <code>` | Submit phone verification code (**must mix in non-numeric characters**, see notes) | SuperAdmin | `/code 1a2b3c4d5` |
| `/pass <password>` | Submit account 2FA password | SuperAdmin | `/pass mypassword` |
| `/password <key>` | Set API interface access password | Admin | `/password newsecret` |
| `/proxy <URL>` | Set proxy (supports SOCKS, HTTP, MTProxy, and TG protocols; `off` to disable) | Admin | `/proxy socks5://proxy.example.com:1080` |
| `/dc <ID>` | Specify UserBot's data center (1-5) | Admin | `/dc 2` |
| `/allow <ID>` | Add user ID to whitelist | Admin | `/allow 123456789` |
| `/disallow <ID>` | Remove user ID from whitelist or delete by index (`#N`) | Admin | `/disallow #0` or `/disallow 123456789` |
| `/channel <ID>` | Dynamically set the bound default channel ID | Admin | `/channel 1001234567890` |
| `/workers <1-4>` | Dynamically adjust concurrent download coroutines | Admin | `/workers 2` |
| `/site <URL>` | Dynamically update the domain/proxy address for direct links | Admin | `/site https://newdomain.com` |
| `/size <size>` | Dynamically set max cache size | Admin | `/size 64M` or `/size 100MB` |
| `/info [keyword] [lines]` | View system running logs (supports keyword filtering, default 10 lines) | Admin | `/info error 20` |
| `/check <hash>` | View user info corresponding to hash | Admin | `/check a1b2c3` |
| `/port <port>` | Dynamically set HTTP service port (takes effect after restart) | Admin | `/port 8081` |
| `/add <alias>` | Add search channel alias (used for search function) | Admin | `/add @mychannel` or `/add mychannel` |
| `/del <alias or index>` | Remove search channel alias (`#N` by index, otherwise by alias) | Admin | `/del #0` or `/del mychannel` |
| `/addrule <regex>` | Add regex filter rule (used to filter group messages) | Admin | `/addrule .*spam.*` |
| `/delrule <index or content>` | Remove regex filter rule (`#N` by index, otherwise by content) | Admin | `/delrule #0` or `/delrule .*spam.*` |
| `/list <category>` | List configs of the specified category | Admin | `/list channels` or `/list ids` or `/list rules` |

Paged command diagnostics, logs, and management lists use a conservative limit of 4000 UTF-8 bytes per page and repeat the heading. Chinese text, emoji, and HTML escaping can increase the page count. Lists keep their original zero-based indices and mark later fragments of an oversized entry with `(续)`. Diagnostic text and whitespace within log lines are preserved, with HTML shown literally. Splits preserve individual Unicode code points; combining sequences and joined emoji can still span pages.

### Getting Direct Links

**Method 1: Forward Media**
- Forward media messages (images, videos, documents, etc.) to the Bot in Telegram
- The Bot will automatically recognize them and reply with a direct link that supports chunk streaming

**Method 2: Send Message Link**
- Send a Telegram message link (format: `t.me/c/xxx/yyy` or `t.me/username/yyy`)
- The Bot will automatically parse the link and generate a download address

**Method 3: Use HTTP API**
- Call the `/link` interface directly to parse the link and get the direct link

For a batch of Bot links, each copyable URL stays whole and usually has a “点击直接下载” download anchor. If displaying the URL twice would exceed the page budget, that entry falls back to the copyable address alone. If one URL plus its heading still cannot fit, the batch is rejected before any page is sent. Pages are sent in sequence; a send error stops later pages and does not retract pages already sent successfully. Requesting the links again can repeat earlier pages. These rules concern Bot replies; the HTTP `/link` JSON response is described below.

## HTTP API Interface

All interfaces are provided by the built-in HTTP service, listening on port `8080` by default. Root status and health endpoints are public. If `password` is configured, protected endpoints require authentication parameters in the request URL.

### `GET /`

Returns server running status, **no authentication required**.

**Response Example**:
```json
{
  "版本": "v1.1.4",
  "域名": "https://example.com",
  "端口": 8080,
  "缓存": "32 MB",
  "并发": 2,
  "运行时间": "1d 2h 3m 4s"
}
```

### Health Checks and Request Methods

| Path | HTTP status and response | Scope |
|------|--------------------------|-------|
| `/livez`, `/healthz` | `200`, `{"status":"ok"}` | The local handler can respond |
| `/readyz` | Local login state `3`: `200`, `{"status":"ready"}`; every other state: `503`, `{"status":"not_ready"}` | Local login state only |

The root path and these three health paths require no authentication. Their current handlers accept any request method; use `GET` for checks. `/readyz` neither checks whether client objects exist nor sends a Telegram request. A `ready` response does not guarantee upstream connectivity or a successful download.

Protected endpoints match method names exactly: `/stream` and `/sources` support `GET` and `HEAD`; `/pic`, `/link`, `/list`, `/search`, and `/comments` support only `GET`. Other methods return `405` with an `Allow` header listing the accepted methods. This check precedes authentication, parameter parsing, and remote calls. Accepted methods must still pass each endpoint's authentication and parameter checks.

Paths are case-sensitive. The dispatcher removes only one trailing `/`; `/stream/<decimal digits>/<single filename segment>` also has its own path pattern. A matched path must still pass authentication and parameter validation. Unknown paths return `404` without a redirect, including when the request method is unsupported.

### Numeric Rules for Shared Query Parameters

These rules describe the shared parameter parser; each endpoint still has its own required fields, login and authentication checks. Repeated query keys use only the first value, including an empty value. Integers are not trimmed. A `+` in the URL decodes to a space; use `%2B` for a plus sign.

- `page` defaults to `1` when absent, invalid, negative or outside the local integer parsing range. The parser retains `0`, which list and search treat as the first page. `limit` defaults to `20` when absent, invalid or nonpositive. Parsable values above `100` are capped at `100`; integer parsing overflow falls back to `20`.
- `offset` may be absent or empty and defaults to `0`. Valid signed 32-bit negative values become zero; invalid or out-of-range values produce a parameter error. `cid` is a signed 64-bit integer: absent, empty or zero uses the configured default channel, while invalid or out-of-range values do not fall back. For direct `cid` input to `/stream`, `/pic`, `/sources` or `/comments`, use the negative marked channel-ID form (e.g., `-1001234567890`). The HTTP layer does not convert a bare positive number to a channel ID; it may be interpreted as a user ID. Endpoints map parameter errors to `400`, but earlier method, login or authentication checks may reject the request first.
- A positive 32-bit query `mid` takes precedence. If absent, invalid, nonpositive or out of range, the parser tries `/stream/<digits>/<filename>`; an out-of-range path number becomes `0`, subject to later endpoint validation. Invalid or out-of-range `uid` becomes `0`; valid negative values are retained by the parser.
- `reverse` is true for `1`, `t`, `T`, `true`, `TRUE` or `True`. Recognized false values and unrecognized spellings are false; whitespace is not trimmed.

---

### `GET /stream` / `HEAD /stream` — Streaming / Download Interface

Core download interface, supports HTTP Range requests, enabling drag-and-play in browsers or players.

**URL Format**:
```
/stream?cid={cid}&mid={mid}&cate={bot|user}&key={key}&download=true
```

**Or use pseudo-static format (better player compatibility)**:
```
/stream/{mid}/{filename}?cid={cid}&key={key}
```

| Parameter | Required | Description |
|:---|:---:|:---|
| `cid` | No | Channel ID (negative format, e.g., `-1001234567890`). Can be omitted if `channelID` is set in `config.json` |
| `cname` | No | Channel username/alias (e.g., `@mychannel`); choose either this or `cid`, can resolve public or private channels |
| `mid` | Yes | Message ID (positive integer) |
| `cate` | No | Download client selection: `user` (uses UserBot, can access private channels) or `bot` (default). Automatically falls back to Bot if UserBot is not logged in |
| `download` | No | Uses attachment mode (`Content-Disposition: attachment`) only when the first query value is exactly lowercase `true`; all other values use inline mode |
| `key` | No* | Plaintext access password (required if `password` is set, mutually exclusive with hash) |
| `hash` | No* | Hash authentication (required if `password` is set) |

**Range requests and response headers**:

The table describes range handling for nonempty files after successful media resolution. A subsequent download failure can still cause a `GET` request to return an error or end early.

| Request condition | Current response |
|:---|:---|
| No `Range` | `200`, with the full file size in `Content-Length` and no `Content-Range` |
| A satisfiable single `bytes=A-B`, `bytes=A-`, or `bytes=-N` range | `206`, with `Content-Range: bytes A-B/size` and the requested byte count as the length; a range covering the entire file still returns `206` |
| An unrecognized range unit or comma-separated multiple ranges | Ignores `Range` and handles the request as a full `200` response |
| An unsatisfiable range, such as a start at or beyond the file size, a reversed interval, or `bytes=-0` | `416`, with `Content-Range: bytes */size` |
| Any nonempty `If-Range`, including a date, tag, or invalid value | Ignores `Range` and handles the request as a full `200` response; no `ETag` or `Last-Modified` validator is currently provided |

The `bytes` unit is case-insensitive. An end beyond EOF is clamped to the last byte; a positive suffix longer than the file covers the entire file. For a valid zero-byte document, `HEAD` without a range returns `200` with length `0`; `HEAD` or `GET` with `bytes=0-` or a positive suffix range returns `416`. A zero-byte `HEAD` request with a nonempty `If-Range` ignores `Range` and returns `200` with length `0`.

`HEAD` still runs authentication, parameter checks, and message/forwarded-source resolution, then applies the range handling above; a successful request skips file-content downloading. `200/206` media responses advertise `Accept-Ranges: bytes`. `Content-Type` is mapped from the selected media snapshot's filename extension, with `application/octet-stream` for unknown extensions. `Content-Disposition` uses the same filename, provides an ASCII fallback and UTF-8 `filename*`, and removes ASCII C0 and DEL control characters. The pseudo-static path's `{filename}` does not override these response metadata. Authentication, parameter, message lookup, or client checks can fail before these headers are set, so error responses are not guaranteed to carry the media headers above; the range header for `416` is shown in the table.

**Request tracing and logs**: Every request entering the `/stream` handler receives a newly generated server `X-Request-ID` response header; incoming values are not reused. Trace summaries and stream-worker logs share this ID. Generic logs such as message lookup are not guaranteed to include it. For tracing, HEAD requests and requests that never enter the media-transfer stage produce only a finish summary.

The finish summary contains `request_id`, `outcome`, method, channel/message IDs, filename, range, `expected_bytes`, `sent_bytes`, `elapsed_ms`, and error text. `sent_bytes` counts media bytes accepted by `ResponseWriter`, excluding error-response bodies; it does not confirm client receipt. `completed` requires the written byte count to equal the expected range length. The tracer does not directly read or log the URL query string (such as `key` or `hash`); filenames and error text use quoted, escaped formatting.

| `outcome` | Meaning |
|:---|:---|
| `completed` | Media writes finished with the expected byte count |
| `incomplete` | Tracing entered the media-transfer stage, but no completion or error classification was recorded at finish |
| `metadata` | HEAD passed media and range checks; no media body is written and `sent_bytes=0` |
| `rejected` | A direct rejection, such as a method, authentication, parameter, or range check; an error from the initial target-message lookup is classified by cause, including request-context cancellation |
| `downstream_closed` / `downstream_timeout` | A recognized disconnect or timeout during a write; takes precedence over simultaneous request cancellation |
| `canceled` / `request_timeout` | Request cancellation or an expired request-context deadline |
| `upstream_timeout` / `media_changed` / `upstream_error` | Upstream timeout, changed media, or another upstream error when not superseded by the request-context state |
| `write_error` | Another write failure outside the disconnect, timeout, and cancellation categories above |

**Features**:
- For forwarded media with valid source channel and message IDs, the server attempts to resolve the source message one hop away. If that snapshot contains downloadable media, its media, filename, and size take precedence; lookup failure or non-downloadable media leaves the forwarded copy selected. No HTTP redirect is sent, and the source is not checked against the file originally forwarded: replacing the source post can change the file returned from the cache or lookup. Once the source is selected, download failure does not fall back to the forwarded copy.
- Attempts to refresh expired file references and continue within the retry budget; failure can end the response and require a new request

---

### `GET /pic` — Thumbnail Retrieval Interface

Gets the maximum size thumbnail of the specified Telegram media file (video, image, document).

**URL Format**:
```
/pic?cid={cid}&mid={mid}&cate={bot|user}&key={key}
```

| Parameter | Required | Description |
|:---|:---:|:---|
| `cid` | No | Channel ID (negative format, e.g., `-1001234567890`). Can be omitted if `channelID` is set in `config.json` |
| `cname` | No | Channel username/alias (e.g., `@mychannel`); either this or `cid` (choose one) |
| `mid` | Yes | Message ID (positive integer) |
| `cate` | No | Download client selection: `user` (uses UserBot) or `bot` (default) |
| `key` / `hash` | No* | Authentication parameters (required if `password` is set) |

> This interface usually returns an `image/jpeg` format. If the message has no thumbnail, it returns `404 Not Found`.

---

### `GET /link` — Link Parsing Interface

Returns a JSON array of metadata for downloadable media in Telegram messages, from private or public channels. Use the returned `cid` and `mid` to request `/stream`; a successful request to this endpoint returns `200` JSON.

Anchor lookups prefer a logged-in UserBot and fall back to Bot when UserBot is not logged in; `cate` does not change this selection. Resolving a public username that is absent from the channel cache also requires an available UserBot client. Message and comment access depends on the corresponding account's permissions.

**URL Format**:
```
/link?link={TG_LINK}&key={key}&hash={hash}
```

| Parameter | Required | Description |
|:---|:---:|:---|
| `link` | Yes | Telegram message links, normally written as complete `http://` or `https://` URLs; the scheme and `t.me` host are case-insensitive. A single value may contain multiple message links separated by whitespace; URL-encode the entire value. If `link` is repeated as a query parameter, only its first value is read. |
| `key` / `hash` | No* | Authentication parameters, as above; a nonempty `key` takes precedence over `hash`. |
| `offset` | No | Message offset for reply lists, default `0`; negative values become `0`, and invalid 32-bit integers return `400`. Plain message links do not use it for pagination. |
| `reverse` | No | Sort the merged results by message ID: descending by default (`false`), ascending with `true`. |

The links inside `link` determine the target channels and messages. `page`, `limit`, and `filter` do not control this endpoint's pagination, result count, or video size filtering. Shared parameter parsing still validates the integer format of `cid` and `offset`, even when they are unused for target selection or pagination.

**Supported Link Formats**:

- Private channel: `https://t.me/c/1234567890/100`
- Public channel: `https://t.me/channelname/100`
- Reply-list mode: `https://t.me/channelname/100?comment=50`

**Multiple links and responses**: Recognized links are processed individually. A link is skipped if parsing or lookup fails, or if it yields no downloadable media. When the request completes normally, any media in the final result produces a `200` array without separate failure details. No recognized valid message links, or all links failing or yielding no downloadable media, produces `404` text.

A single link's results are deduplicated by conversation and message ID; merging across links retains duplicates. Repeated links or different links into the same album can therefore produce repeated items. Final sorting uses message ID across all channels, rather than input order or timestamps; the relative order of equal message IDs in different channels is unspecified. The response is a bare array without a `more` field, stream URL fields, or an HTTP redirect; `username` may be empty.

**Reply-list mode**: A positive `comment` or `thread` parameter enables a reply-list query for the original post; its numeric value does not select a specific reply. For the same post and `offset`, `comment=50` and `comment=51` issue the same query. Results may contain media from other replies and may omit the numbered reply. This endpoint treats `thread` as the same compatibility switch and does not guarantee Telegram topic-ID targeting.

Each reply link queries up to 100 replies by default; use the separate `offset` parameter for pagination. This endpoint does not return `hasMore`. Results may retain downloadable media from the original post and expand albums, so the number of returned items can exceed 100; excluding non-file media can also leave fewer items than replies. These rules also apply to private-channel reply links.

**Error check order**: Non-`GET` methods first return `405` with `Allow: GET`. Authentication failures then return `401`, followed by `400` for invalid `cid` or `offset` integers. A missing or empty `link`, or one that does not begin with case-insensitive `http`, returns `400`. This is a permissive prefix check rather than strict HTTP(S) scheme validation: for example, `httpjunk https://t.me/c/101/7` passes the entry check and allows the later valid link to be extracted. Passing that check can still lead to `404` when no valid media is found; individual upstream errors also fall into this empty-result handling.

**Response Example**:
```json
[
  {
    "ext": ".mp4",
    "src": "Video Title2",
    "name": "example2.mp4",
    "username": "mychannel",
    "mid": 101,
    "cid": -1001234567890,
    "gid": 0,
    "size": 104857600,
    "date": 1672531200
  },
  {
    "ext": ".mp4",
    "src": "Video Title",
    "name": "example.mp4",
    "username": "mychannel",
    "mid": 100,
    "cid": -1001234567890,
    "gid": 0,
    "size": 104857600,
    "date": 1672531200
  }
]
```

---

### `GET /list` — Channel Content List Interface

Gets the media list of a specified channel. UserBot must be logged in.

**URL Format**:
```
/list?cname={channel_alias}&page={page}&limit={limit}&offset={offset_id}&filter={size_filter}&key={key}
```

| Parameter | Required | Description |
|:---|:---:|:---|
| `cname` | No | Comma-separated channel aliases/usernames (e.g., `@channelname` or `channelname`); surrounding whitespace and empty entries are removed, while duplicates are retained. An omitted or all-empty value returns an empty list without falling back to configured channels |
| `page` | No | Server cursor page number, default `1`; arbitrary page jumps are not supported, as explained below |
| `offset` | No | Explicit message offset ID, default `0`; a positive value takes precedence over the page number |
| `limit` | No | Upstream batch size per channel, default `20`, max `100`; not a hard cap on returned media items |
| `filter` | No | Minimum video file size, e.g., `10M`, default `0` (no size filter); videos equal to the threshold are retained, and other media are unaffected. Values map to `cname` positions; empty or missing values are `0`. A single value applies only to the first channel. |
| `reverse` | No | Sort this batch's media by ascending message ID within each channel; default `false` means descending. Does not change upstream pagination direction. |
| `key` / `hash` | No* | Authentication parameters (same as above) |

**Multi-channel response rules (`/list`)**:

- Successful channel results follow the requested channel order, regardless of completion order. An empty success retains its channel entry with `item: []`.
- Partial failures return `200` JSON with failed channels omitted and no per-channel errors. The top-level `more` is the OR of all successful channel flags, including empty successes; flags from failed channels are ignored.
- When every queried channel fails, the response is `502`, `text/plain`; the body starts with `所有频道列表获取失败: ` followed by the first error in requested channel order. With no channels, the response is `200` JSON with `items: []` and `more: false`.

**Pagination contract (`/list` and `/search`)**:

- A positive `offset` is used directly. The server reads a cached page cursor only when `page > 1` and `offset = 0`. A missing, expired, or evicted cursor falls back to offset `0`; the server does not walk earlier pages. Jumping pages or continuing after a restart can therefore repeat first-page content.
- Cursors are scoped by endpoint, supplied channel identifier, and `limit`, plus the current keyword for search. The scope excludes `filter`, `reverse`, and user sessions. The process-wide offset cache holds at most `32` entries, valid for `1` hour from the latest write; reads do not renew them. Callers share and can reset the same query's cursors. A successful first page with offset `0` replaces that query's old cursors; a failed query or cancellation detected at publication does not update them. Pages do not share a fixed media snapshot.
- `limit` applies to the raw query batch. Undownloadable media and size filtering can reduce the output, while boundary-album expansion in `/list` can increase it beyond `limit`. Each channel's `more` flag means only that the raw count exactly equals `limit`, without checking whether a next page exists; it can remain `true` after all items are filtered out. The top-level `more` aggregates this flag from successful queries, so `/search` can return `items: []` with `more: true`.

**Response Example**:
```json
{
  "more": false,
  "items": [
    {
      "more": false,
      "id": "mychannel",
      "channel": "My Channel Name",
      "item": [
        { 
          "ext": ".mp4",
          "src": "Video Title",
          "name": "example.mp4", 
          "mid": 100, 
          "cid": -1001234567890, 
          "gid": 0,
          "size": 104857600,
          "date": 1672531200
        }
      ]
    }
  ]
}
```

---

### `GET /search` — Channel Content Search Interface

Concurrent full-text retrieval in channels selected by `cname` or the configuration. UserBot must be logged in.

Channel tasks from `/list` and `/search` share a process-wide admission count, with one slot per task. Each request checks admission against `2 × workers` from its initial configuration snapshot. Waiting observes request cancellation and has no separate queue timeout. Started tasks release their slots on exit; canceling a request does not release a slot while its task is still running. Changing `workers` does not revoke active tasks, and admission is not guaranteed to be FIFO. This does not impose a common limit on all Telegram RPCs or download streams.

**URL Format**:
```
/search?keywords={keywords}&page={page}&limit={limit}&offset={offset_id}&key={key}
```

| Parameter | Required | Description |
|:---|:---:|:---|
| `keywords` | Yes | Comma-separated keywords; one value applies to all selected channels, while multiple values pair with channel positions as described below |
| `page` | No | Server cursor page number, default `1`; follows the pagination contract below `/list` |
| `limit` | No | Upstream batch size for each channel/keyword query actually run, default `20`, max `100`; filtering may return fewer items |
| `offset` | No | Explicit message offset ID, default `0`; a positive value takes precedence over the page number |
| `filter` | No | Minimum video file size, default `0` (no size filter); videos equal to the threshold are retained, and other media are unaffected. A single value applies to all channels; multiple values map to channel positions, with empty or missing entries treated as `0`. |
| `reverse` | No | Sort this batch's media by ascending message ID within each channel; default `false` means descending. Does not change upstream pagination direction. |
| `cname` | No | Comma-separated channel aliases. After trimming whitespace and removing empty entries, a nonempty list replaces the configured channels; otherwise the configuration is used. Duplicates are retained. |
| `key` / `hash` | No* | Authentication parameters (same as above) |

**Keyword pairing and result aggregation**:

- One keyword is searched in every selected channel. Multiple keywords pair with channel positions: `cname=alpha,beta&keywords=one,two` runs only `alpha/one` and `beta/two`, rather than every keyword in every channel. Splitting keywords preserves empty positions. After trimming whitespace, an empty value or exactly `#` skips that channel. Channels without a keyword are skipped, and surplus keywords are ignored. Skips do not shift later keywords or the channel positions used for `filter`.
- A missing or empty `keywords` string returns `400`. A nonempty string containing only whitespace, `#`, or empty comma-separated entries skips the corresponding queries. On normal completion, no channels or all queries skipped returns `200` with `{"more":false,"items":[]}`.
- If any executed query succeeds, including a query with no media, normal completion returns `200` JSON. Failed queries are omitted, with no separate error details. Only when every executed query returns an error does the response become `502` text containing the first error received; that error need not come from the first channel listed.
- `items` includes only nonempty successful results, appended in arrival order rather than necessarily channel order. `more` is the logical OR of `HasMore` from all successful queries, including those with no media; values from failed queries are ignored. Partial failures or empty `items` can therefore accompany `200` and `more=true`.

**Response Example**:
```json
{
  "more": true,
  "items": [
    {
      "id": "mychannel",
      "channel": "My Channel Name",
      "word": "search keyword",
      "item": [
        { 
          "ext": ".mp4",
          "src": "Video Title",
          "name": "example.mp4", 
          "mid": 100, 
          "cid": -1001234567890, 
          "size": 104857600
        }
      ]
    }
  ]
}
```

---

### `GET /sources` — Get Media from a Message's Media Group

Returns the downloadable files obtained from the specified message's media group in one query, without pagination. Accepts `GET` and `HEAD`; `HEAD` still runs parameter checks and the album lookup.

**URL Format**:
```
/sources?cid={channel_ID}&cname={channel_username}&mid={message_ID}&cate={bot_or_user}&filter={size_filter}&reverse={ascending_order}&key={key}
```

| Parameter | Required | Description |
|:---|:---:|:---|
| `cid` or `cname` | Yes* | Use a negative marked channel ID, e.g., `-1001234567890`. After trimming whitespace and removing empty entries, only the first `cname` is used and takes priority over `cid`. If no target is supplied, a configured default channel can be used; `cid=0` also falls back to that default. |
| `mid` | Yes | A positive 32-bit message ID within the media group; an ordinary message outside a media group returns `404`. |
| `cate` | No | Defaults to `bot`. `user` selects UserBot when logged in and falls back to Bot otherwise; other values use Bot. |
| `filter` | No | Minimum video file size, default `0` (no size filtering). Only the first comma-separated entry is used; an empty or invalid size means `0`. Videos exactly at the threshold remain; other media are unaffected. |
| `reverse` | No | Sort by message ID in ascending order; default `false` means descending order. |
| `key` / `hash` | No* | Authentication parameters (same as above). |

An uncached, nonnumeric `cname` is resolved through UserBot and requires an available UserBot client. `page`, `offset`, and `limit` do not paginate or truncate the album result; the shared parameter parser still validates the integer format of `offset`.

The response is a single object with `more` fixed to `false`, an empty `word`, and an `item` array. If an album was obtained but all entries are filtered out or lack downloadable media, the response is `200` with `item: []`; failure to obtain an album returns `404`. The group `id` and `channel` come from the anchor message's channel metadata and do not change with filtering or sorting. Without that metadata, `id` uses the username stored in the message cache and `channel` is empty.

Checks run in this order: method, authentication and shared parameters, selected client, then target channel and message ID. Methods other than `GET` / `HEAD` return `405` with `Allow: GET, HEAD`; authentication failures return `401`, malformed `cid` / `offset` integers, missing channel information, or an invalid/missing message ID return `400`, and an unavailable selected client returns `503`. Anchor lookup failures, invalid media-group anchors, album lookup errors, and empty albums return `404`. After either lookup returns, a canceled request context stops response writing.

**Response Example**:
```json
{
  "more": false,
  "id": "mychannel",
  "word": "",
  "channel": "My Channel Name",
  "item": [
    {
      "ext": ".mp4",
      "src": "Video Title",
      "name": "example.mp4",
      "username": "mychannel",
      "mid": 100,
      "cid": -1001234567890,
      "gid": 123456,
      "size": 104857600,
      "date": 1672531200
    }
  ]
}
```

---

### `GET /comments` — List a Page of Media from Message Comments

Extracts one batch of comment media. UserBot must be logged in with a client available; `cate` does not switch this endpoint to the Bot client.

**URL Format**:
```
/comments?cid={channel_ID}&cname={channel_username}&mid={source_post_ID}&offset={offset_id}&page={page}&limit={batch_size}&filter={size_filter}&reverse={sort_direction}&key={key}
```

| Parameter | Required | Description |
|:---|:---:|:---|
| `cid` / `cname` | Conditional | Channel ID (use the negative marked form, e.g., `-1001234567890`) or username. A nonempty `cname` takes precedence; only the first nonempty entry in a comma-separated list is used. If both are omitted, configured `channelID` can supply the channel |
| `mid` | Yes | Source post ID, rather than a comment ID in the discussion group |
| `offset` | No | Explicit reply message offset ID, default `0`; a positive value takes precedence over the page number |
| `page` | No | Server cursor page number, default `1`; pages cannot be skipped arbitrarily, as explained below |
| `limit` | No | Upstream reply batch size, default `20`, maximum `100`; this is not a cap on returned media |
| `filter` | No | Minimum video file size, default `0` (no size filtering). Videos equal to the threshold are retained; other media are unaffected. Only the first comma-separated entry is used; an empty or invalid first entry means `0` |
| `reverse` | No | Sort this batch by message ID in ascending order; default `false` means descending. This does not change upstream pagination direction |
| `key` / `hash` | No* | Authentication parameters (same as above) |

**Pagination and response rules**:

- With `offset = 0`, start at the first page and request subsequent pages in order for the same source post and `limit`. Cursors are scoped by the source channel's identity, `mid`, and `limit`, excluding `filter`, `reverse`, and caller identity. The process shares `32` offset cache entries with a lifetime of `1` hour after writing; reads do not extend it. A successful first page replaces that query's old cursors; failure or cancellation at publication preserves them. Pagination does not pin a reply snapshot.
- When `page > 1` and no positive `offset` is supplied, that page's cursor must exist. A missing, expired, or evicted cursor, or no matching cursor after changing `limit`, returns `500` with the text “获取评论失败”. A positive `offset` allows independent pagination.
- Downloadable source post media are retained on every page, alongside downloadable replies in the current batch. This endpoint does not expand albums automatically. `limit` applies only to the reply batch, so output may contain one extra source file or fewer files after media and size filtering. `more` means the raw reply count reached `limit`; it can remain `true` after all media are filtered out and does not confirm that another page exists.
- Success returns `200` JSON with exactly one group in `items`. When no media survive, the group's `item` is `[]`, and `id` and `channel` are empty strings. Group metadata is taken from retained media before sorting and may identify the source channel or the discussion group. Each file uses its own `cid` and `mid`; the source post and replies may belong to different channels.
- The method check runs first: requests other than `GET` receive `405` with `Allow: GET`. Authentication runs next and returns `401` on failure. After authentication, malformed or out-of-range integers in `cid` / `offset` return `400` before the login check. Supplying `cname` does not bypass integer validation of `cid`.
- Once parsing succeeds, a missing login or UserBot client returns `401`. The handler then checks `mid` and channel information; an invalid message ID or missing channel information returns `400`. Invalid values for `page`, `limit`, `filter`, and `reverse` follow their respective fallback or normalization rules described above and in the shared parameter notes.
- A source post query error or an empty result returns `404`; a comment query error returns `500`. If a query error branch detects that the request context has been canceled, it ends without writing that error response. Error bodies are text.

**Response Example**:
```json
{
  "more": true,
  "items": [
    {
      "id": "commentChannel",
      "channel": "Comment Channel Name",
      "item": [
        {
          "ext": ".mp4",
          "src": "Comment title",
          "name": "example.mp4",
          "mid": 100,
          "cid": -1001234567890,
          "gid": 0,
          "size": 104857600
        }
      ]
    }
  ]
}
```

---

### 💡 Authentication Explanation

When `password` is nonempty, protected endpoints accept either a `key` password or a `hash` token. An empty `password` bypasses this authentication check, including requests with incorrect credentials. Status and health endpoints remain public.

| Method | URL parameter | Meaning |
|:---|:---|:---|
| Password | `key=yourpassword` | The configured access password |
| Signed token | `hash=v2_...` | A 128-bit HMAC-SHA256 token used by newly generated links |

A new token is `v2_` followed by 32 lowercase hex characters encoding the first 16 HMAC-SHA256 bytes. The message is `tgfilebot:hash:v2:{uid}`, with a decimal ID and the UTF-8 bytes of `password` as the key. The token index contains nonzero owner, administrator and whitelist IDs; generating a signature for an ID does not itself authorize that ID. Possession of an indexed token passes this authentication check, without a separate `uid` HTTP parameter.

Only the first value of each parsed parameter is used. Parameter names are case-sensitive, and values are matched exactly without trimming whitespace. A nonempty `key` takes priority over `hash`: an incorrect password rejects the request even with a valid token, while a correct password passes even with an invalid `hash`. The first `hash` is checked only when the first `key` is empty; later duplicate values are ignored.

A runtime configuration refresh saves the configuration first, then publishes the new configuration and rebuilds the access index under the same write lock. A failed save keeps the old configuration and tokens in use. After a change to a new nonempty password, passwords and both token formats are checked against the new configuration. Clearing `password` disables this authentication check.

Legacy six-character MD5 hashes remain accepted by default to preserve existing links. They are the first six lowercase hex characters of `MD5(decimal ID + password)`. Legacy hashes can collide: a shared value resolves to the lower numeric UID, and removing that member may leave the same short value valid for another retained member. After migrating links, set `disableLegacyHash` to `true` and restart to disable short hashes; signed tokens and the password remain available. Enable this option for new deployments; accepting legacy hashes retains the guessing risk of 24-bit tokens.

```python
import hashlib
import hmac

uid = 8888
password = "mypass"
message = f"tgfilebot:hash:v2:{uid}".encode()
hash_value = "v2_" + hmac.new(password.encode(), message, hashlib.sha256).hexdigest()[:32]
print(f"?hash={hash_value}")
```

---

## Technical Architecture Highlights

### 1. Producer-Consumer Concurrent Model

This project uses the **Producer-Consumer** pattern to handle file streams:

- **Producer (Streamer)**: Workers assign their own 1 MiB-aligned chunks, enqueue each task descriptor, then download or read cached bytes and deliver them through that task's completion channel. Configured `workers` is clamped to 1–4; the number started is also limited by the file's chunk count and the chunks touched by this Range request.
- **Consumer (HTTP Handler)**: Takes tasks in queue order, waits for each task's data or error, and writes the response sequentially. A queued task need not be complete; later chunks can finish downloading first.
- **Ordering Guarantee**: `TaskMu` serializes chunk assignment and enqueueing. The FIFO task channel and per-task waits preserve response byte order. Waiting on a full queue does not hold the media lock or depend on `sync.Cond`.
- **Queue Capacity**: Each stream's task channel holds `min(max(1, floor(maxSize / 1 MiB)), file chunk count, 64)` tasks; an invalid `maxSize` first falls back to 32 MiB. This bounds queued task count, not total process memory: workers, response data, shared caches and dependency buffers add overhead.
- **Cancellation and Cleanup**: Enqueueing on a full queue also watches task-budget cancellation. Request cancellation or `clean()` when the handler returns cancels the stream. Each task's data channel has capacity one and receives at most one delivery. Cleanup neither drains the queue nor waits for all workers to exit; workers release their pools on exit.

### 2. Auto Reference Refreshing Mechanism

Addressing the `file_reference` expiration issue within Telegram:

- On `FILE_REFERENCE_EXPIRED`, the program re-fetches the message to update the reference and uses it for the current download only if the media identity matches.
- Within a large-file stream, a refresh gate and version number coordinate concurrent refreshes of the same old version: after one successful update, waiting workers reuse the new reference. That reference can be refreshed again if it expires; a single lookup across separate requests is not guaranteed.
- Strict partial-range requests for small files retry only that range. Buffered whole-file downloads clear the buffer after refreshing; if another download attempt remains, they restart from the beginning. Buffered bytes are not retained as resumable progress.
- Retries are bounded by attempt limits, task budgets, and request cancellation. Refresh failure, repeated expiration, or replaced media can end the request; refresh latency and continuous transfer duration are not guaranteed.
- Small-file requests return `409 Conflict` if media replacement is detected before sending the response. Large-file requests may already have sent `200`/`206` headers; a later failure ends the body and can leave the client with incomplete data, requiring a new request.
- Reference renewal checks apply to the current download. Separate requests, including multiple Range requests, do not pin one media snapshot; a new request can return a replacement file from the source message.

### 3. Multi-level Cache Optimization System

| Cache Type | Function | Capacity |
|:---|:---|:---|
| **Message Cache** | Reuse message-query results | Up to 256 query-result entries; each can contain multiple messages |
| **Channel Cache** | Reuse username-to-channel or peer resolution | Up to 16 resolution entries; numeric IDs are resolved directly without entering this table |
| **Head Chunk Cache** | Optimize sequential playback and preloading | Up to 4 media keys; each file's head window is capped at 8 MiB |
| **Tail Chunk Cache** | Optimize fast-forward (seek to end) scenarios | Up to 4 media keys; each file's tail window is capped at 8 MiB |

When a new key needs space, the entry with the oldest `Time` in that table is evicted. Timestamp updates differ by path, so this is not one strict LRU policy. Message-query keys include the client category, channel, message IDs or offset, keywords, applicable filters and requested count. ID lookups ignore filters; capacity counts query results.

Homepage/search lists are reused for 30 seconds from their cached `Time`. A hit alone does not extend this period; other refresh paths can update the timestamp. Complete pages anchored by message IDs or offsets, and channel resolutions, do not use this TTL. An expired list query returns an error if fetching fails rather than serving the old list. Cache hits do not guarantee visibility of remote deletions or replacements.

For large-file streams, each head/tail window is capped at the smaller of `maxSize / 2` and 8 MiB. Files below 2 MiB have zero-sized windows; from 2 MiB to below 16 MiB, each side is also limited to about half the file, rounded down to KiB; files of 16 MiB or more use the per-side cap. With the default 32 MiB `maxSize`, both sides of one file total at most 16 MiB. This is a window budget, not a hard limit on all caches, concurrent queues or process memory. Chunk keys include the channel, message and stable media identity: renewed references can reuse the same file's chunks, while replacement files do not reuse old-file chunks.

### 4. Advanced Network Fault Tolerance

- **Progressive Retry**: Large-file chunk timeouts, download connection failures, and ordinary network errors use linear backoff (500ms × the current attempt number, capped at 3s). The base limit is 3 attempts, or 6 when a chunk starts within the first 1MB of the file or lies near the end of the requested range; timeouts and FloodWait may use an extra wait allowance, subject to the task budget and request cancellation.
- **Chunk Extra-Wait Allowance**: The first task per stream to win the initialization atomic flag receives 4 extra waits; later tasks receive 3. Timeout and FloodWait events consume the same allowance.
- **Backoff and Exit**: Timeouts wait 500ms × the current base-attempt number, capped at 3s, even after the extra allowance is exhausted; FloodWait waits for the parsed value plus 1 second, capped at 24 hours. Ordinary errors back off only while base attempts remain, and the final ordinary error is returned unchanged without another wait. When the final base attempt returns a timeout or FloodWait, it waits before reporting the maximum retry count. Request or task cancellation can interrupt these waits.
- **Flood Handling**: Telegram rate limit errors advance a process-wide wait deadline without shortening it. Chunk workers wait before download attempts and recheck the deadline after waking. The client Flood callback waits for its own reported error; this does not gate every RPC, and calls already in flight may continue.
- **Download Disconnections**: On `ErrWorkerTCPDead`, a large-file chunk releases its pool and retries within the remaining allowance; a small-file download ends the current request. This error alone does not mark or wake the Bot/User main connection.
- **Main Connection Probing**: `handleMs` probes when `TCPDead` is set or the recorded connection status has not been updated for over 30 minutes. Concurrent maintenance for the same client and category is coalesced; a failed Ping leads to at most 3 reconnect attempts. Failure may end the request, and canceling one waiter does not stop shared maintenance.
- **Timeout Control**: Chunk downloads pass an 8s request timeout to the dependency and use a base task budget of 90s, extendable for FloodWait. Main connection maintenance has a 45s budget, with up to 15s per Ping. Each streamed response write sets a 60s write deadline; these budgets constrain their respective operations.
- **Task Timing and Extensions**: The 90s budget starts when the task creates it before enqueueing, so queueing consumes budget too. FloodWait can only move the task deadline later, to the shared wait deadline in Unix seconds plus 90s; repeated or earlier values do not add time. When an old timer fires, it rechecks the shared deadline. Parent-request cancellation or its deadline can still end the task sooner. Successively later FloodWait deadlines can keep extending the budget, so 90s is not a total duration limit for the HTTP response.
- **Completed Results and Cancellation**: The worker and the HTTP consumer waiting for its chunk share the task budget. A ready result can still be consumed after that budget ends, preserving chunks completed before a slow write. The request context is checked before waiting and again after receiving a result; a result is discarded if either check observes cancellation. Cancellation can still occur between the final check and the response write; they do not form one atomic commit.
- **Connection Pool Management**: Each worker owns a pool object. The current local gogram dependency shares the underlying download connection by client and DC, so closing a pool releases its reference. Pool initialization failures fall back to a temporary pool, and workers release their pools on exit.

### 5. Permission Management Architecture

```
SuperAdmin (Main administrator, has all permissions)
├── Login Management: /qr, /phone, /code, /pass
├── Global Settings: /site, /size, /port, /password
├── Whitelist Management: /allow, /disallow
└── Channel/Rule Management: /add, /del, /addrule, /delrule

Admin (Administrator, has all permissions except login)
├── Global Settings
├── Whitelist Management
└── Channel/Rule Management

White (Whitelist user, basic access only)
└── /start View status
```

---

## Troubleshooting

### Issue 1: UserBot Login Failed

**Symptom**: No response or error prompt after sending `/qr`.

**Troubleshooting Steps**:
1. Check if `id` and `hash` in `config.json` are correct.
2. Ensure network connection is normal (if needed, configure proxy `/proxy`).
3. Check if the specified DC is available, try `/dc 2` or `/dc 4` to switch.
4. View log output `tail -f files/log.log` for specific error messages.

> 💡 If the account has Two-Step Verification (2FA) enabled, QR login is unavailable (a Telegram limitation); the program will prompt you to log in via `/phone <number>` instead.

**Sessions and Retries**:
- Connection or initialization failures and QR error cleanup attempt to close resources already created while preserving existing on-disk sessions. Check the network, proxy and configuration using the logs, then retry `/qr` or `/phone <number>`.
- If the current client's identity query returns an RPC error or no user, the client and session files remain. A state waiting for a code or password returns to not logged in; an already logged-in state remains. A result from an obsolete client cannot reset a client published later.
- If the current client returns an identity that differs from `userID`, the program first attempts to close its resources, then attempts to delete `user.session` and non-directory entries matching `user_*.cache` in the `-files` directory, then attempts to rebuild the client. Deletion failures are logged. This rule does not select `user.cache`, Bot files, configuration files or directories whose names match `user_*.cache`.

To deliberately discard an existing login, stop the program and back up the actual `-files` directory before handling the UserBot session and caches you intend to discard. A temporary timeout alone does not establish that a session is damaged.

### Issue 2: Slow Download Speed or Frequent Timeouts

**Symptom**: `/stream` interface requests often return 504 or are very slow.

**Cause Analysis**:
- `workers` setting is too low, insufficient concurrency.
- Telegram rate limiting (FloodWait), program automatically waits.
- Unstable network connection.

**Solution**:
```bash
# Increase concurrent coroutines (be cautious, too high may trigger risk control)
/workers 3

# Switch data center
/dc 1

# Increase cache size
/size 64M

# Check network connection and proxy settings
/proxy socks5://your-proxy:1080
```

### Issue 3: File Reference Expired Error (FILE_REFERENCE_EXPIRED)

**Symptom**: Errors occur midway when downloading large files.

**Cause**: Telegram file references expire automatically.

**Handling**: The program attempts to refresh within its retry and timeout limits. If a request fails, check that the original message remains accessible and its file has not been replaced, then issue a new request. A large-file response that has already started may be incomplete. Restarting clears in-memory caches but cannot restore a deleted or replaced original file:
```bash
# Restart the program to clear cache
docker restart tgfilebot
# Or if running locally, press Ctrl+C and restart
```

### Issue 4: API Interface Returns 401 Unauthorized

**Symptom**: 401 error returned when calling API interfaces.

**Cause**: Password authentication failed.

**Solution Steps**:
1. Ensure `password` in `config.json` is not empty.
2. Verify that the URL contains the correct authentication parameters (`key` or `hash`).
3. If using `hash` authentication, recalculate the hash value.

```python
# Python hash calculation example
import hashlib
uid = 123456789
password = "mypass"
import hmac
hash_val = "v2_" + hmac.new(password.encode(), f"tgfilebot:hash:v2:{uid}".encode(), hashlib.sha256).hexdigest()[:32]
# Use: ?hash={hash_val}
```

### Issue 5: Concurrent Search Timeout

**Symptom**: Returns a timeout when calling the `/search` interface.

**Possible causes**: The request may be waiting for a slot shared by `/list` and `/search`, an upstream query, or network processing. A timeout alone does not identify the stage responsible.

**Solution**:
```bash
# Limit the number of search channels (specify a single channel via cname parameter)
/search?keywords=keyword&cname=@mychannel

# Or reduce search channels
/list channels  # View current channels
/del index      # Delete infrequently used channels
```

---

## Performance Optimization Suggestions

### 1. Concurrent Parameter Tuning

```json
{
  "workers": 2,     // Start testing from 2, gradually increase to 3-4
  "maxSize": 32M    // 32-64MB is a relatively balanced cache size
}
```

### 2. Proxy Configuration

If running in China or regions where Telegram is restricted:

```bash
/proxy socks5://proxy.example.com:1080
```

### 3. Data Center Selection

```bash
/dc 1   # China region
/dc 2   # Europe
/dc 4   # US
# Choose the nearest DC based on network latency
```

### 4. Cache Pre-warming

These caches are populated in memory by queries and downloads and are rebuilt after a restart:

- Query frequently used channel lists in advance if useful; homepage/search results still follow the 30-second freshness rule.
- Head/tail chunks are populated by actual downloads within media-key and window limits. No fixed warm-up period is required.

---

## Security Advice

### ⚠️ Important Security Tips

1. **Password Management**
   - Do not hardcode passwords in the code; use environment variables.
   - Regularly change `password` and recalculate `hash`.
   - Use `hash` authentication instead of plaintext `key`.

2. **Sensitive Information Protection**
   - Do not share the `config.json` file.
   - Do not expose this service on the public network (use reverse proxy + HTTPS).
   - Do not log sensitive information such as API Tokens and phone numbers.

3. **Account Security**
   - Regularly check account login locations and activities.
   - Enable Telegram Two-Step Verification (2FA).
   - Do not run this program on untrusted code/environments.

4. **Network Security**
   ```bash
   # Use HTTPS reverse proxy (Nginx example)
   server {
       listen 443 ssl;
       server_name example.com;
       
       ssl_certificate /path/to/cert.pem;
       ssl_certificate_key /path/to/key.pem;
       
       location / {
           proxy_pass http://localhost:8080;
       }
   }
   ```

---

## Notes

### Risk Control

- **Frequent Downloads**: Frequently using UserBot for large file downloads may touch Telegram API limits.
- **Suggested Config**: Set `workers` in a reasonable range (1-4, recommended 2).
- **Spaced Downloads**: Avoid continuous large downloads; give the account time to buffer.
- **Monitor Rate Limits**: Observe `FLOOD_WAIT` errors in program logs; if they appear frequently, reduce concurrency.

### Verification Code Input Limitation ⚠️ **IMPORTANT**

Due to Telegram's security policies, when submitting the `/code` verification code via a Bot message, Telegram servers will detect that the code is sent automatically (the bot is not a real person) and therefore reject it.

**Solution (Must be done manually)**:

1. Receive the 6-digit verification code sent by Telegram, e.g., `12345`
2. **Randomly insert any non-numeric characters** (letters, symbols, spaces all work) between the verification code digits.
   - Example: `12345` → `1a2b3c4d5` or `1-2-3-4-5` or `1 2 3 4 5`
3. **Manually** (no copy-pasting automated messages) send the obfuscated string to the Bot.
   - Command Example: `/code 1a2b3c4d5`
4. The program will automatically filter out all non-numeric characters and extract the real verification code `12345` to log in.

**Principle**: Telegram monitors the sending behavior of the "raw verification code string". By mixing in random characters, the message content no longer fully matches the verification code, bypassing this restriction.

---

## Differences Between Bot and UserBot & Risks

### Bot

- **Official Support**: Provided officially by Telegram, created and managed via @BotFather.
- **API Limits**: Functionality is limited by the TeleBot API, used for interacting with users, sending messages, managing groups, etc.
- **Security**: Bot accounts are relatively secure; they cannot log into the client like normal users, nor can they access users' private chat history.
- **Use Cases**: Public services, automated tasks, information pushing, etc.

### UserBot

- **Simulates User**: Achieves automated operations by simulating normal Telegram user behavior.
- **Permission Level**: Logs in using the user's API ID and API Hash, possessing the same permissions as a normal user.
- **Powerful Features**: Can perform all operations a normal user can (access private chats, send any type of file, join channels, etc.).

### Potential Risks

⚠️ **Before using UserBot, please fully understand the following risks**:

| Risk Type | Description | Mitigation Measures |
|:---|:---|:---|
| **Account Security** | Providing Telegram account credentials (API ID, API Hash, phone number) to the program; vulnerabilities or malicious use may lead to account theft. | Regularly view login records, enable 2FA, only run on trusted servers. |
| **Terms of Service** | Telegram's Terms of Service may prohibit or limit UserBot use; excessive abuse may result in account restrictions or even permanent bans. | Adhere to reasonable use policies, avoid frequent massive operations. |
| **Privacy Leakage** | UserBot can access all chat histories and contact information of the account. | Only run open-source code; audit it yourself or have someone trusted audit it. |
| **Stability** | UserBots are based on reverse engineering or unofficial APIs and are easily affected by Telegram updates. | Update the dependency library `gogram` promptly, follow community updates. |

**In this project, UserBot is primarily used for**:
- Obtaining direct links to media files that normal Bots cannot directly access.
- Accessing files in private channels.
- Performing high-performance stream transmission via the UserBot identity.

**Suggestions**:
- Use a dedicated Telegram account to run this program; do not use your daily account.
- Regularly back up session files (`files/*.session`) for emergencies.
- Enable Telegram account Two-Step Verification (2FA).
- Carefully check code changes; only use versions from trusted sources.

---

## License

This project is licensed under the [Apache 2.0](LICENSE) License.

---

## Changelog

### v1.1.6
- ✅ Fixed concurrent write out-of-order issues in message cache: transitioned from "lock-modify-then-publish immutable snapshot" to "**all writers perform copy-on-write and atomic swap under lock**", ensuring lock-free readers always observe a complete new or old snapshot, eliminating race conditions on underlying array modifications.
- ✅ Fixed crash during `/phone` login when users enter non-digit characters in verification codes (e.g., `1a2b3c`): added `stripNonDigits` helper to filter out non-numeric characters before `LoginByPhone`, ensuring only pure digit strings are passed to MTProto library.
- ✅ Improved parsing and formatting of multiple `t.me` links in `/link` command:
    - Removed default global deduplication to allow parsing **multiple distinct links** in a single message (e.g., `t.me/c/...` and `t.me/s/...` in the same album).
    - Call `parseTelLink` independently for each link and retain the first successful result, preventing subsequent failures from overriding previously parsed links.
    - Corrected `formatLink` logic to ensure each link independently builds parameters and sends requests, no longer relying on global hashes (`linkHashes`) to merge results.
- ✅ Fixed redundant processing of **private chat messages** during group management regex matching (`/parse group`, `admin`, etc.): added nil checks for `msg.MessageMediaWebPage` and `msg.MessageMediaDocument` to ensure regex matching only runs on group/channel media messages, preventing wasted computation and false positives.
- ✅ Optimized log cleanup (`/clean`) logic to support "keep only specified ID" or "delete only specified ID" operations based on `CleanRealm` parameter:
    - Retain only specified ID (`Keep != ""`): traverse files, compute hashes, and only delete files where `hash != Keep`.
    - Delete only specified ID (`Keep == ""`): traverse files, compute hashes, and only delete files where `hash == Keep`.
    - Fixed logic flaw where `Keep` and `Delete` parameters were conflated, ensuring filter logic strictly aligns with parameter intent.


### v1.1.5
- ✅ Fixed multi-link extraction keeping only the last result; each link is now resolved independently
- ✅ Stream downloads now abort with proper error logs when a chunk fails, instead of silently truncating the response per Content-Length
- ✅ Fixed a nil pointer crash during QR login for accounts with 2FA enabled; now guides users to `/phone` login instead
- ✅ Login flows are serialized with a lock, so concurrent `/phone` and `/qr` commands no longer start multiple logins at once
- ✅ Group management regex rules now only apply in groups/channels and no longer affect private chats
- ✅ API `limit` parameter is now capped at 100 (excess values are clamped), negative `offset`/`mid` are rejected
- ✅ HTTP Range requests whose start lies beyond EOF now return `416` per RFC 7233
- ✅ Message cache switched to lock-free immutable snapshots (copy-on-write), reducing allocations and lock contention under high concurrency
- ✅ With password auth enabled, channel posts without an individual sender no longer produce dead direct links (they are skipped with an explicit error instead)

### v1.1.4
- ✅ Enhanced concurrent download stability
- ✅ Optimized cache management strategies
- ✅ Improved error handling and logging
- ✅ Supported more search filtering options
- ✅ Optimized TCP disconnection detection and automatic recovery

### v1.0.0
- ✅ Initial release, supporting basic streaming downloads and Bot management

---

## Contribution Guidelines

PRs and Issues are welcome! Please ensure:
- Code complies with existing style
- Necessary tests are added
- Related documentation is updated
- Clear PR descriptions are provided

---

## FAQ

**Q: What video formats are supported?**  
A: Supports all video formats supported by Telegram (MP4, WebM, MKV, etc.), depending on the media type.

**Q: Can multiple people use it at the same time?**  
A: Yes, the program supports concurrent requests and multi-user authentication.

**Q: Is downloading files from private channels supported?**  
A: Yes, requires UserBot to be logged in and the `cate=user` parameter to be set.

**Q: Will the program save the downloaded files?**  
A: No, the program is only responsible for streaming forwarding and does not store any downloaded content.

**Q: How to monitor the program status?**  
A: Access the `GET /` endpoint, view the log file `files/log.log`, or use the `/info` command in the bot chat as an administrator or higher.

---

## Getting Help

- 📖 Check the troubleshooting section in this README
- 🐛 Submit an Issue to report problems
- 💬 Check closed Issues for similar problems
- 📝 Refer to comments and godoc in the project source code
