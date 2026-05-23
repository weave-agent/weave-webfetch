# weave-webfetch

A web content fetching extension for [weave](https://github.com/weave-agent/weave).

## Description

The `webfetch` tool fetches content from URLs and returns clean, readable text, markdown, or HTML. No API key required.

## Install

```bash
weave install github.com/weave-agent/weave-webfetch
```

Or install from a local path:

```bash
weave install /path/to/weave-webfetch
```

## Usage

Once installed, the `webfetch` tool is available automatically in weave sessions.

```
webfetch(url="https://example.com/article", format="markdown")
```

### Parameters

- `url` (string, required): URL to fetch. Must start with `http://` or `https://`.
- `format` (string, optional): Output format. One of `text`, `markdown`, or `html`. Defaults to `markdown`.

### Output formats

- **text**: For HTML, extracts the body text, collapses whitespace, and returns plain text. For plain-text and JSON responses, returns the response body unchanged.
- **markdown**: For HTML, converts the full page to markdown. For plain-text and JSON responses, returns the response body unchanged.
- **html**: For HTML, extracts the `<body>` HTML and wraps it in a minimal HTML document. For plain-text and JSON responses, escapes the response body in a `<pre>` element.

> **Note on content types:** The tool accepts HTML, XHTML, plain text, markdown, and JSON content types (`text/html`, `application/xhtml+xml`, `text/plain`, `text/markdown`, `application/json`, and `*+json`). Other content types (XML, binary) are rejected.

### Network permissions

Before fetching a URL, `webfetch` submits the request to weave guardian as a network action. Depending on the active guardian profile, the fetch may proceed, prompt for approval, or return a guardian error without making the HTTP request.

### Configuration

The tool can be configured via `weave.yaml`:

```yaml
tools:
  webfetch:
    timeout: 30      # Request timeout in seconds
    max_size: 100000 # Maximum content size in bytes
```

Or via environment variables:

- `WEAVE_WEBFETCH_TIMEOUT` — request timeout in seconds (default: 30)
- `WEAVE_WEBFETCH_MAX_SIZE` — maximum content size in bytes (default: 100000)

> `max_size` limits the raw response body before content extraction. If the raw HTML exceeds this limit, it is truncated before parsing, which may result in incomplete extracted output.
