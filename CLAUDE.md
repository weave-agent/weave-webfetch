# CLAUDE.md — weave-webfetch

Guidance for Claude Code when working on this extension.

## Module

- **Module path**: `github.com/weave-agent/weave-webfetch`
- **Go version**: 1.26.2
- **Depends on**: `github.com/weave-agent/weave` (local replace)

## Extension pattern

This is a weave tool extension. It follows the standard pattern:

1. Define a config struct with JSON tags and defaults.
2. Implement the `sdk.Tool` interface (`Name`, `Definition`, `Execute`).
3. Register in `init()` via `sdk.RegisterTool(name, factory)`. The factory receives `sdk.Config`, `sdk.PreferenceReader`, and the typed `FetchConfig`.

The weave launcher auto-discovers the tool via package import.

## Code style

- Follow the weave codebase conventions.
- Run `golangci-lint run` and `gofumpt -w .` before committing.
- Tests are required for all new functionality.
- Use `moq` for generating mocks (already configured in weave's `CLAUDE.md`).

## Dependencies

- `github.com/PuerkitoBio/goquery` — HTML parsing and text extraction
- `github.com/JohannesKaufmann/html-to-markdown` — HTML to markdown conversion

Add with: `go get github.com/PuerkitoBio/goquery github.com/JohannesKaufmann/html-to-markdown`
