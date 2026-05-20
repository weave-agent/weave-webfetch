# weave-webfetch Extension

## Overview

Add a `webfetch` tool to weave that fetches content from URLs and returns clean text, markdown, or HTML. No API key required. Useful for reading documentation, articles, or any web page content.

- **Problem it solves**: Agent cannot read external web content (docs, blog posts, API references)
- **Key benefits**: Zero setup, no API keys, extracts readable content from noisy HTML
- **Integration**: Auto-discovered via `sdk.RegisterTool`, executes concurrently with other read-only tools

## Context (from discovery)

- **Files/components involved**: New extension repo `github.com/weave-agent/weave-webfetch`
- **Related patterns**: `read`, `grep` — read-only tools; `fetch` in crush as reference
- **Reference implementation**: crush's `fetch` tool at `internal/agent/tools/fetch.go`
- **Dependencies**:
  - `github.com/PuerkitoBio/goquery` — HTML parsing and text extraction
  - `github.com/JohannesKaufmann/html-to-markdown` — HTML to markdown conversion
  - Standard `net/http`

## Development Approach

- **Testing approach**: Regular (code first, then tests)
- Complete each task fully before moving to the next
- Make small, focused changes
- **CRITICAL: every task MUST include new/updated tests** for code changes in that task
- **CRITICAL: all tests must pass before starting next task** — no exceptions
- **CRITICAL: update this plan file when scope changes during implementation**
- Run tests after each change
- Maintain backward compatibility

## Testing Strategy

- **Unit tests**: Required for every task
  - Mock HTTP responses for various content types
  - Test HTML → text extraction
  - Test HTML → markdown conversion
  - Test HTML → body HTML extraction
  - Test size limiting and truncation
  - Test error cases: invalid URL, non-200 status, non-UTF-8 content
- **No E2E tests** — this is a backend tool extension

## Progress Tracking

- Mark completed items with `[x]` immediately when done
- Add newly discovered tasks with ➕ prefix
- Document issues/blockers with ⚠️ prefix

## Implementation Steps

### Task 1: Bootstrap extension module

- [x] Create `go.mod` with module `github.com/weave-agent/weave-webfetch`
- [x] Create `README.md` with tool description and install instructions
- [x] Create `CLAUDE.md` with extension-specific guidance
- [x] Add dependencies: `go get github.com/PuerkitoBio/goquery github.com/JohannesKaufmann/html-to-markdown`
- [x] Verify module builds: `go build ./...`

### Task 2: Implement webfetch tool core

- [x] Create `webfetch.go` with config struct:
  ```go
  type FetchConfig struct {
      Timeout int `json:"timeout" default:"30" env:"TIMEOUT"`
      MaxSize int `json:"max_size" default:"100000" env:"MAX_SIZE"`
  }
  ```
- [x] Implement `webfetchTool` struct with `sdk.Tool` interface
- [x] Implement `init()` with `sdk.RegisterTool[FetchConfig]`
- [x] Implement HTTP fetching:
  - Validate URL starts with `http://` or `https://`
  - HTTP GET with `User-Agent: weave/1.0` header
  - Context-aware timeout
  - Read body with `io.LimitReader` to `max_size`
  - Validate UTF-8
- [x] Implement content extraction by format:
  - `text`: `goquery` → `doc.Find("body").Text()` → collapse whitespace with `strings.Fields`
  - `markdown`: `html-to-markdown` converter on full HTML
  - `html`: `goquery` → `doc.Find("body").Html()`, wrap in `<html><body>`
- [x] Implement truncation: if content exceeds `max_size`, truncate and append notice

### Task 3: Write tests for webfetch tool

- [x] Write tests for `extractTextFromHTML` with various HTML structures
- [x] Write tests for `convertHTMLToMarkdown` with complex HTML
- [x] Write tests for `extractBodyHTML` with valid/invalid HTML
- [x] Write tests for `fetchURL` with mocked HTTP client (200, 404, timeout, non-UTF-8)
- [x] Write tests for size limiting and truncation
- [x] Write tests for URL validation
- [x] Run tests: `go test ./...` — must pass

### Task 4: Polish and validate

- [x] Add tool description markdown file (`webfetch.md`)
- [x] Verify tool definition JSON schema is correct
- [x] Run linter: `make lint` or `golangci-lint run`
- [x] Run formatter: `make fmt`
- [x] Verify test coverage is 80%+

### Task 5: Integration test with weave core

- [x] Install extension locally: `weave install /path/to/webfetch` (already at ~/.weave/extensions/webfetch)
- [x] Verify `weave list` shows the extension
- [x] Run weave and verify `webfetch` appears in tool list
- [x] Test fetching various URLs (docs, blog, raw HTML)
- [x] Verify each format (text, markdown, html) works correctly

## Technical Details

### Tool definition

- Name: `webfetch`
- Parameters:
  - `url` (string, required): URL to fetch, must start with http:// or https://
  - `format` (string, optional): `text`, `markdown`, or `html`; default `markdown`

### Processing flow

1. Validate `url` and `format` manually in `Execute()` — check URL is non-empty and starts with `http://` or `https://`, validate format is one of `text`, `markdown`, `html`
2. Create HTTP GET request with context timeout
3. Execute request, check status 200
4. Read body with limit reader
5. Validate UTF-8
6. Extract content based on format:
   - **text**: Parse HTML → extract body text → collapse whitespace
   - **markdown**: Convert HTML to markdown via `html-to-markdown`
   - **html**: Extract body HTML, wrap in minimal HTML document
7. Truncate if exceeds max_size
8. Return `sdk.ToolResult{Content: extracted}`

### HTTP client setup

```go
transport := http.DefaultTransport.(*http.Transport).Clone()
transport.MaxIdleConns = 100
transport.MaxIdleConnsPerHost = 10
transport.IdleConnTimeout = 90 * time.Second
client := &http.Client{
    Timeout:   time.Duration(cfg.Timeout) * time.Second,
    Transport: transport,
}
```

### Size handling

```go
const defaultMaxSize = 100000

body, err := io.ReadAll(io.LimitReader(resp.Body, int64(t.maxSize)+1))
if err != nil { ... }

content := string(body)
if len(content) > t.maxSize {
    content = content[:t.maxSize]
    content += fmt.Sprintf("\n\n[Content truncated to %d bytes]", t.maxSize)
}
```

## Post-Completion

**Manual verification:**
- Test fetching various page types (docs, blogs, GitHub raw, API docs)
- Verify markdown output quality for common documentation sites
- Test with very large pages to verify truncation
- Test with non-HTML content (plain text, JSON) to verify graceful handling

**External system updates:**
- Add `webfetch` to first-run bootstrap list in `weave/internal/extmanage/bootstrap.go`
- Create GitHub repo `weave-agent/weave-webfetch`
