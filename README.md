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

- **text**: Extracts the body text, collapses whitespace, and returns plain text.
- **markdown**: Converts the full HTML page to markdown.
- **html**: Extracts the `<body>` HTML and wraps it in a minimal HTML document.

> **Note on non-HTML content:** The tool is optimized for HTML pages. Fetching non-HTML content (plain text, JSON, XML) may produce unexpected results in `text` and `markdown` formats. Use `html` format for raw content.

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
