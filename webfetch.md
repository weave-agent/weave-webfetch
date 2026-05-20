# webfetch

Fetch content from a URL and return it as clean text, markdown, or HTML. No API key required.

## Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `url` | string | yes | URL to fetch. Must start with `http://` or `https://`. |
| `format` | string | no | Output format: `text`, `markdown`, or `html`. Default is `markdown`. |

## Output formats

- **text** — Extracts visible text from the HTML body, collapsing whitespace and removing scripts and styles.
- **markdown** — Converts the full HTML page to markdown using `html-to-markdown`.
- **html** — Extracts the HTML content of the `<body>` tag and wraps it in a minimal `<html><body>...</body></html>` document.

> **Note on non-HTML content:** The tool is optimized for HTML pages. Fetching non-HTML content (plain text, JSON, XML) may produce unexpected results in `text` and `markdown` formats. Use `html` format for raw content.

## Examples

Fetch a page as markdown (default):

```json
{
  "url": "https://example.com/article"
}
```

Fetch a page as plain text:

```json
{
  "url": "https://example.com/article",
  "format": "text"
}
```

Fetch a page as HTML:

```json
{
  "url": "https://example.com/article",
  "format": "html"
}
```

## Configuration

The tool accepts the following configuration values:

| Name | Type | Default | Description |
|------|------|---------|-------------|
| `timeout` | int | 30 | HTTP request timeout in seconds. |
| `max_size` | int | 100000 | Maximum content size in bytes. Content exceeding this limit is truncated with a notice appended. Truncation happens on the raw response before content extraction. |

Configuration can be provided via:
- Weave settings file (`tools.webfetch.timeout`)
- Environment variables (`WEAVE_WEBFETCH_TIMEOUT`, `WEAVE_WEBFETCH_MAX_SIZE`)
- CLI flags

## Error handling

The tool returns an error result (`isError: true`) for:
- Missing or empty URL
- URL that does not start with `http://` or `https://`
- Invalid format value
- HTTP non-2xx status codes
- Network timeouts
- Non-UTF-8 response content

## Notes

- The tool sends a `User-Agent: weave/1.0` header with all requests.
- Content is read using a size limiter to prevent memory exhaustion from very large pages.
- The tool is read-only and safe to execute concurrently with other tools.
