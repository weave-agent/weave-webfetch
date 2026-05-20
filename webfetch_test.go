package webfetch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	md "github.com/JohannesKaufmann/html-to-markdown"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/weave-agent/weave/sdk"
)

func newTestTool(maxSize int) *webfetchTool {
	return &webfetchTool{
		maxSize: maxSize,
		httpClient: &http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}

				return nil
			},
		},
		converter: md.NewConverter("", true, nil),
	}
}

func TestWebfetchTool_Name(t *testing.T) {
	tool := newTestTool(1000)
	assert.Equal(t, "webfetch", tool.Name())
}

func TestWebfetchTool_Definition(t *testing.T) {
	tool := newTestTool(1000)
	def := tool.Definition()
	assert.Equal(t, "webfetch", def.Name)
	assert.NotEmpty(t, def.Description)
	assert.NotNil(t, def.Parameters)
}

func TestWebfetchTool_Execute_MissingURL(t *testing.T) {
	tool := newTestTool(1000)
	result, err := tool.Execute(context.Background(), map[string]any{})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content, "url is required")
}

func TestWebfetchTool_Execute_EmptyURL(t *testing.T) {
	tool := newTestTool(1000)
	result, err := tool.Execute(context.Background(), map[string]any{"url": "  "})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content, "url is required")
}

func TestWebfetchTool_Execute_InvalidURLScheme(t *testing.T) {
	tool := newTestTool(1000)
	result, err := tool.Execute(context.Background(), map[string]any{"url": "ftp://example.com"})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content, "http:// or https://")
}

func TestWebfetchTool_Execute_NonStringURL(t *testing.T) {
	tool := newTestTool(1000)
	result, err := tool.Execute(context.Background(), map[string]any{"url": 123})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content, "url is required")
}

func TestWebfetchTool_Execute_InvalidFormat(t *testing.T) {
	tool := newTestTool(1000)
	result, err := tool.Execute(context.Background(), map[string]any{
		"url":    "https://example.com",
		"format": "xml",
	})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content, "format must be one of")
}

func TestWebfetchTool_Execute_NonStringFormat(t *testing.T) {
	html := `<html><body><h1>Hello</h1></body></html>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(html))
	}))
	defer server.Close()

	tool := newTestTool(10000)
	result, err := tool.Execute(context.Background(), map[string]any{
		"url":    server.URL,
		"format": 123,
	})
	require.NoError(t, err)
	assert.False(t, result.IsError)
	assert.Contains(t, result.Content, "Hello")
}

func TestWebfetchTool_Execute_EmptyStringFormat(t *testing.T) {
	html := `<html><body><h1>Hello</h1></body></html>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(html))
	}))
	defer server.Close()

	tool := newTestTool(10000)
	result, err := tool.Execute(context.Background(), map[string]any{
		"url":    server.URL,
		"format": "",
	})
	require.NoError(t, err)
	assert.False(t, result.IsError)
	assert.Contains(t, result.Content, "Hello")
}

func TestWebfetchTool_Execute_FetchSuccess(t *testing.T) {
	html := `<html><body><h1>Hello</h1><p>World</p></body></html>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "weave/1.0", r.Header.Get("User-Agent"))
		w.WriteHeader(http.StatusOK)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(html))
	}))

	defer server.Close()

	tool := newTestTool(10000)
	result, err := tool.Execute(context.Background(), map[string]any{
		"url":    server.URL,
		"format": "text",
	})
	require.NoError(t, err)
	assert.False(t, result.IsError)
	assert.Contains(t, result.Content, "Hello")
	assert.Contains(t, result.Content, "World")
}

func TestWebfetchTool_Execute_StatusNotOK(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	tool := newTestTool(10000)
	result, err := tool.Execute(context.Background(), map[string]any{
		"url": server.URL,
	})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content, "404")
}

func TestWebfetchTool_Execute_NonUTF8(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte{0x80, 0x81, 0x82})
	}))
	defer server.Close()

	tool := newTestTool(10000)
	result, err := tool.Execute(context.Background(), map[string]any{
		"url": server.URL,
	})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content, "not valid UTF-8")
}

func TestWebfetchTool_Execute_Truncation(t *testing.T) {
	largeHTML := `<html><body><p>` + strings.Repeat("a", 200) + `</p></body></html>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(largeHTML))
	}))
	defer server.Close()

	tool := newTestTool(50)
	result, err := tool.Execute(context.Background(), map[string]any{
		"url":    server.URL,
		"format": "text",
	})
	require.NoError(t, err)
	assert.False(t, result.IsError)
	assert.Contains(t, result.Content, "[Raw response truncated to 50 bytes before extraction]")
}

func TestExtractTextFromHTML(t *testing.T) {
	tests := []struct {
		name     string
		html     string
		expected string
	}{
		{
			name:     "simple paragraph",
			html:     `<html><body><p>Hello world</p></body></html>`,
			expected: "Hello world",
		},
		{
			name:     "multiple elements",
			html:     `<html><body><h1>Title</h1><p>Paragraph one</p><p>Paragraph two</p></body></html>`,
			expected: "TitleParagraph oneParagraph two",
		},
		{
			name:     "nested elements",
			html:     `<html><body><div><p>Nested <strong>bold</strong> text</p></div></body></html>`,
			expected: "Nested bold text",
		},
		{
			name:     "whitespace collapse",
			html:     `<html><body><p>  lots   of    spaces  </p></body></html>`,
			expected: "lots of spaces",
		},
		{
			name:     "no body tag",
			html:     `<p>just a paragraph</p>`,
			expected: "just a paragraph",
		},
		{
			name:     "empty body",
			html:     `<html><body></body></html>`,
			expected: "",
		},
		{
			name:     "script and style ignored",
			html:     `<html><body><script>alert('x')</script><p>visible</p><style>.x{}</style></body></html>`,
			expected: "visible",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := extractTextFromHTML(tt.html)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestExtractTextFromHTML_InvalidHTML(t *testing.T) {
	// goquery is lenient with invalid HTML
	got, err := extractTextFromHTML(`<not-closed`)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestExtractTextFromHTML_ComplexStructure(t *testing.T) {
	html := `<html><head><title>Title</title></head><body>
		<header>Header nav</header>
		<main>
			<article>
				<h1>Article Title</h1>
				<p>First paragraph.</p>
				<p>Second paragraph with <a href="/x">link</a>.</p>
				<ul><li>Item 1</li><li>Item 2</li></ul>
			</article>
			<aside>Sidebar content</aside>
		</main>
		<footer>Footer info</footer>
	</body></html>`

	got, err := extractTextFromHTML(html)
	require.NoError(t, err)
	assert.Contains(t, got, "Article Title")
	assert.Contains(t, got, "First paragraph")
	assert.Contains(t, got, "Item 1")
	assert.Contains(t, got, "Item 2")
	assert.Contains(t, got, "Sidebar content")
	assert.Contains(t, got, "Footer info")
}

func TestConvertHTMLToMarkdown(t *testing.T) {
	tool := newTestTool(1000)

	tests := []struct {
		name        string
		html        string
		mustContain []string
	}{
		{
			name:        "heading",
			html:        `<h1>Hello</h1>`,
			mustContain: []string{"Hello"},
		},
		{
			name:        "paragraph",
			html:        `<p>Hello world</p>`,
			mustContain: []string{"Hello world"},
		},
		{
			name:        "link",
			html:        `<a href="https://example.com">link text</a>`,
			mustContain: []string{"link text", "https://example.com"},
		},
		{
			name:        "unordered list",
			html:        `<ul><li>First</li><li>Second</li></ul>`,
			mustContain: []string{"First", "Second"},
		},
		{
			name:        "ordered list",
			html:        `<ol><li>One</li><li>Two</li></ol>`,
			mustContain: []string{"One", "Two"},
		},
		{
			name:        "blockquote",
			html:        `<blockquote><p>A quote</p></blockquote>`,
			mustContain: []string{"A quote"},
		},
		{
			name:        "code block",
			html:        `<pre><code>func main() {}</code></pre>`,
			mustContain: []string{"func main()"},
		},
		{
			name:        "image",
			html:        `<img src="pic.png" alt="description">`,
			mustContain: []string{"description", "pic.png"},
		},
		{
			name:        "bold and italic",
			html:        `<p><strong>Bold</strong> and <em>italic</em></p>`,
			mustContain: []string{"Bold", "italic"},
		},
		{
			name:        "table",
			html:        `<table><tr><th>Name</th><th>Age</th></tr><tr><td>Alice</td><td>30</td></tr></table>`,
			mustContain: []string{"Alice", "30"},
		},
		{
			name:        "nested structure",
			html:        `<div><h2>Section</h2><p>Text with <a href="/x">link</a> and <code>code</code>.</p></div>`,
			mustContain: []string{"Section", "link", "code"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tool.convertHTMLToMarkdown(tt.html)
			require.NoError(t, err)

			for _, want := range tt.mustContain {
				assert.Contains(t, got, want)
			}
		})
	}
}

func TestExtractContent_UnsupportedFormat(t *testing.T) {
	tool := newTestTool(1000)
	_, err := tool.extractContent("<p>test</p>", "xml")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported format")
}

func TestExtractBodyHTML(t *testing.T) {
	tests := []struct {
		name     string
		html     string
		expected string
	}{
		{
			name:     "simple body",
			html:     `<html><body><p>Hello</p></body></html>`,
			expected: "<html><body><p>Hello</p></body></html>",
		},
		{
			name:     "body with attributes",
			html:     `<html><body class="main"><div>Content</div></body></html>`,
			expected: "<html><body><div>Content</div></body></html>",
		},
		{
			name:     "no html wrapper",
			html:     `<body><p>Hello</p></body>`,
			expected: "<html><body><p>Hello</p></body></html>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := extractBodyHTML(tt.html)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestExtractBodyHTML_InvalidHTML(t *testing.T) {
	// goquery is lenient with invalid HTML
	got, err := extractBodyHTML(`<not-closed`)
	require.NoError(t, err)
	assert.Equal(t, "<html><body></body></html>", got)
}

func TestExtractBodyHTML_NoBodyTag(t *testing.T) {
	got, err := extractBodyHTML(`<div>Content without body tag</div>`)
	require.NoError(t, err)
	assert.Contains(t, got, "Content without body tag")
}

func TestExtractBodyHTML_EmptyDocument(t *testing.T) {
	got, err := extractBodyHTML("")
	require.NoError(t, err)
	assert.Equal(t, "<html><body></body></html>", got)
}

func TestFetchURL_RequestCreationError(t *testing.T) {
	tool := newTestTool(1000)
	// A URL with a null byte should fail request creation
	_, err := tool.fetchURL(context.Background(), "http://example.com/\x00bad", "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create request")
}

func TestFetchURL_ReadBodyError(t *testing.T) {
	errorBody := &errorReader{err: errors.New("read failed")}

	tool := &webfetchTool{
		maxSize: 1000,
		httpClient: &http.Client{
			Transport: &errorRoundTripper{body: errorBody},
		},
		converter: md.NewConverter("", true, nil),
	}

	_, err := tool.fetchURL(context.Background(), "http://example.com", "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "read body")
}

// errorReader is an io.ReadCloser that always returns an error.
type errorReader struct {
	err error
}

func (e *errorReader) Read(_ []byte) (int, error) {
	return 0, e.err
}

func (e *errorReader) Close() error {
	return nil
}

// errorRoundTripper is an http.RoundTripper that returns a response with a given body.
type errorRoundTripper struct {
	body io.ReadCloser
}

func (e *errorRoundTripper) RoundTrip(_ *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       e.body,
		Header:     http.Header{"Content-Type": []string{"text/html"}},
	}, nil
}

func TestFetchURL_ContextTimeout(t *testing.T) {
	// Use an already-canceled context to guarantee a timeout error.
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Nanosecond)
	defer cancel()

	// Wait briefly to ensure the context is expired.
	time.Sleep(10 * time.Millisecond)

	tool := newTestTool(1000)

	_, err := tool.fetchURL(ctx, "http://example.com", "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "fetch url")
}

func TestFetchURL_SizeLimit(t *testing.T) {
	largeContent := strings.Repeat("x", 200)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(largeContent))
	}))
	defer server.Close()

	tool := newTestTool(50)
	result, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.NoError(t, err)
	assert.Contains(t, result, "[Raw response truncated to 50 bytes before extraction]")
}

func TestFetchURL_ExactSizeLimit(t *testing.T) {
	content := strings.Repeat("x", 100)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(content))
	}))
	defer server.Close()

	tool := newTestTool(100)
	result, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.NoError(t, err)
	assert.Equal(t, strings.Repeat("x", 100), result)
	assert.NotContains(t, result, "truncated")
}

func TestFetchURL_Non200Status(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	tool := newTestTool(1000)
	_, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "500")
}

func TestFetchURL_UTF8Truncation(t *testing.T) {
	// Multi-byte UTF-8 characters: each "é" is 2 bytes, each "中" is 3 bytes
	// Create content where truncation would split a multi-byte character
	content := strings.Repeat("a", 48) + "é" + strings.Repeat("b", 100)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(content))
	}))
	defer server.Close()

	tool := newTestTool(50)
	result, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.NoError(t, err)
	assert.Contains(t, result, "[Raw response truncated to 50 bytes before extraction]")
	// The result should be valid UTF-8 (no split multi-byte characters)
	assert.True(t, utf8.ValidString(result), "truncated result must be valid UTF-8")
}

func TestFetchURL_UnsupportedContentType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"key": "value"}`))
	}))
	defer server.Close()

	tool := newTestTool(1000)
	_, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported content type")
}

func TestFetchURL_TooManyRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path, http.StatusFound) // #nosec G710 — test server redirect loop
	}))
	defer server.Close()

	tool := newTestTool(1000)
	_, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too many redirects")
}

func TestExecute_Formats(t *testing.T) {
	html := `<html><body><h1>Title</h1><p>Paragraph with <a href="/link">link</a>.</p></body></html>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(html))
	}))
	defer server.Close()

	t.Run("text format", func(t *testing.T) {
		tool := newTestTool(10000)
		result, err := tool.Execute(context.Background(), map[string]any{
			"url":    server.URL,
			"format": "text",
		})
		require.NoError(t, err)
		assert.False(t, result.IsError)
		assert.Contains(t, result.Content, "Title")
		assert.Contains(t, result.Content, "Paragraph with link")
	})

	t.Run("markdown format", func(t *testing.T) {
		tool := newTestTool(10000)
		result, err := tool.Execute(context.Background(), map[string]any{
			"url":    server.URL,
			"format": "markdown",
		})
		require.NoError(t, err)
		assert.False(t, result.IsError)
		assert.Contains(t, result.Content, "Title")
		assert.Contains(t, result.Content, "Paragraph")
	})

	t.Run("html format", func(t *testing.T) {
		tool := newTestTool(10000)
		result, err := tool.Execute(context.Background(), map[string]any{
			"url":    server.URL,
			"format": "html",
		})
		require.NoError(t, err)
		assert.False(t, result.IsError)
		assert.Contains(t, result.Content, "<html><body>")
		assert.Contains(t, result.Content, "</body></html>")
		assert.Contains(t, result.Content, "<h1>Title</h1>")
	})

	t.Run("default format is markdown", func(t *testing.T) {
		tool := newTestTool(10000)
		result, err := tool.Execute(context.Background(), map[string]any{
			"url": server.URL,
		})
		require.NoError(t, err)
		assert.False(t, result.IsError)
		assert.Contains(t, result.Content, "Title")
	})
}

func TestInit_ToolRegistered(t *testing.T) {
	assert.True(t, sdk.ToolRegistered("webfetch"))
}

func TestInit_GetTool_DefaultConfig(t *testing.T) {
	tool, err := sdk.GetTool("webfetch", sdk.NoopConfig{})
	require.NoError(t, err)
	assert.Equal(t, "webfetch", tool.Name())

	def := tool.Definition()
	assert.Equal(t, "webfetch", def.Name)
	assert.NotEmpty(t, def.Description)
	assert.NotNil(t, def.Parameters)
}

type mockConfig struct {
	extensionConfig func(scope, name string, target any) error
}

func (m *mockConfig) FilePath() string                         { return "" }
func (m *mockConfig) ProjectDir() string                       { return "" }
func (m *mockConfig) ExtensionConfig(s, n string, t any) error { return m.extensionConfig(s, n, t) }
func (m *mockConfig) IsHeadless() bool                         { return true }
func (m *mockConfig) RespectGitignore() bool                   { return true }

func TestInit_GetTool_ZeroValues(t *testing.T) {
	// Test that zero/negative config values fall back to defaults.
	mock := &mockConfig{
		extensionConfig: func(_, _ string, target any) error {
			if cfg, ok := target.(*FetchConfig); ok {
				cfg.Timeout = 0
				cfg.MaxSize = 0
			}

			return nil
		},
	}

	tool, err := sdk.GetTool("webfetch", mock)
	require.NoError(t, err)
	assert.Equal(t, "webfetch", tool.Name())
}

func TestInit_GetTool_PositiveValues(t *testing.T) {
	mock := &mockConfig{
		extensionConfig: func(_, _ string, target any) error {
			if cfg, ok := target.(*FetchConfig); ok {
				cfg.Timeout = 60
				cfg.MaxSize = 50000
			}

			return nil
		},
	}

	tool, err := sdk.GetTool("webfetch", mock)
	require.NoError(t, err)
	assert.Equal(t, "webfetch", tool.Name())
}
