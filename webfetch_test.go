package webfetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/weave-agent/weave/sdk"
)

func newTestTool(maxSize int) *webfetchTool {
	return &webfetchTool{
		maxSize: maxSize,
		httpClient: &http.Client{
			Timeout:       5 * time.Second,
			CheckRedirect: checkRedirect,
		},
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

func TestGuardianRequest(t *testing.T) {
	req := guardianRequest("https://example.com/path")

	assert.Contains(t, req.ID, "webfetch-guardian-")
	assert.Equal(t, "webfetch", req.ToolName)
	assert.Equal(t, sdk.GuardianActionNetwork, req.Action)
	assert.Equal(t, "Fetch URL: https://example.com/path", req.Description)
	assert.Equal(t, "fetch", req.Metadata["operation"])
	assert.Equal(t, "https://example.com/path", req.Metadata["url"])
}

func TestGuardianRequestRedactsCredentials(t *testing.T) {
	req := guardianRequest("https://user:secret@example.com/path")

	assert.Equal(t, "Fetch URL: https://example.com/path", req.Description)
	assert.Equal(t, "https://example.com/path", req.Metadata["url"])
	assert.NotContains(t, req.Description, "secret")
	assert.NotContains(t, req.Metadata["url"], "secret")
}

func TestFormatGuardianBlock(t *testing.T) {
	req := sdk.GuardianRequest{Action: sdk.GuardianActionNetwork}
	decision := sdk.GuardianDecision{
		ID:      "decision-1",
		Profile: "auto",
		Reason:  "network access denied",
	}

	got := formatGuardianBlock(req, decision)

	assert.Contains(t, got, "guardian: blocked")
	assert.Contains(t, got, "action: network")
	assert.Contains(t, got, "rule: auto")
	assert.Contains(t, got, "reason: network access denied")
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

func TestWebfetchTool_Execute_LocalhostURL(t *testing.T) {
	tool := newTestTool(1000)
	result, err := tool.Execute(context.Background(), map[string]any{"url": "http://localhost/path"})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content, "localhost")
}

func TestWebfetchTool_Execute_LoopbackIP(t *testing.T) {
	tool := newTestTool(1000)
	result, err := tool.Execute(context.Background(), map[string]any{"url": "http://127.0.0.1/path"})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content, "localhost")
}

func TestWebfetchTool_Execute_PrivateIP(t *testing.T) {
	tool := newTestTool(1000)
	result, err := tool.Execute(context.Background(), map[string]any{"url": "http://192.168.1.1/path"})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content, "private")
}

func TestWebfetchTool_Execute_URLWithCredentials(t *testing.T) {
	tool := newTestTool(1000)
	// #nosec G101 — test URL with credentials to verify validation rejects them.
	result, err := tool.Execute(context.Background(), map[string]any{"url": "http://user:pass@example.com/path"})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content, "credentials")
}

func TestWebfetchTool_Execute_NonStandardPort(t *testing.T) {
	tool := newTestTool(1000)
	result, err := tool.Execute(context.Background(), map[string]any{"url": "http://example.com:22/path"})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content, "standard port")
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

func TestExecuteWithGuardian(t *testing.T) {
	t.Run("allow decision permits fetch", func(t *testing.T) {
		var gotReq sdk.GuardianRequest

		requests := 0

		withGuardian(t, &testGuardian{
			decideFn: func(_ context.Context, req sdk.GuardianRequest) (sdk.GuardianDecision, error) {
				gotReq = req

				return sdk.GuardianDecision{
					ID:        "decision-allow",
					RequestID: req.ID,
					Action:    sdk.GuardianDecisionAllow,
				}, nil
			},
		})

		tool := newGuardianTestTool(func(req *http.Request) (*http.Response, error) {
			requests++

			assert.Equal(t, "https://example.com/page", req.URL.String())

			return htmlResponse(req, "<html><body><p>allowed fetch</p></body></html>"), nil
		})

		result, err := tool.Execute(context.Background(), map[string]any{
			"url":    "https://example.com/page",
			"format": "text",
		})
		require.NoError(t, err)
		assert.False(t, result.IsError)
		assert.Contains(t, result.Content, "allowed fetch")
		assert.Equal(t, 1, requests)

		assert.NotEmpty(t, gotReq.ID)
		assert.Equal(t, "webfetch", gotReq.ToolName)
		assert.Equal(t, sdk.GuardianActionNetwork, gotReq.Action)
		assert.Equal(t, "Fetch URL: https://example.com/page", gotReq.Description)
		assert.Equal(t, "fetch", gotReq.Metadata["operation"])
		assert.Equal(t, "https://example.com/page", gotReq.Metadata["url"])
	})

	t.Run("block decision returns guardian error", func(t *testing.T) {
		requests := 0

		withGuardian(t, &testGuardian{
			decideFn: func(_ context.Context, req sdk.GuardianRequest) (sdk.GuardianDecision, error) {
				return sdk.GuardianDecision{
					ID:        "decision-block",
					RequestID: req.ID,
					Action:    sdk.GuardianDecisionBlock,
					Profile:   "strict",
					Reason:    "network blocked",
				}, nil
			},
		})

		tool := newGuardianTestTool(func(req *http.Request) (*http.Response, error) {
			requests++

			return htmlResponse(req, "<html><body>blocked fetch</body></html>"), nil
		})

		result, err := tool.Execute(context.Background(), map[string]any{
			"url":    "https://example.com/blocked",
			"format": "text",
		})
		require.NoError(t, err)
		assert.True(t, result.IsError)
		assert.Contains(t, result.Content, "guardian: blocked")
		assert.Contains(t, result.Content, "action: network")
		assert.Contains(t, result.Content, "rule: strict")
		assert.Contains(t, result.Content, "reason: network blocked")
		assert.Equal(t, 0, requests)
	})

	t.Run("ask decision returns guardian error", func(t *testing.T) {
		requests := 0

		withGuardian(t, &testGuardian{
			decideFn: func(_ context.Context, req sdk.GuardianRequest) (sdk.GuardianDecision, error) {
				return sdk.GuardianDecision{
					ID:        "decision-ask",
					RequestID: req.ID,
					Action:    sdk.GuardianDecisionAsk,
				}, nil
			},
		})

		tool := newGuardianTestTool(func(req *http.Request) (*http.Response, error) {
			requests++

			return htmlResponse(req, "<html><body>ask fetch</body></html>"), nil
		})

		result, err := tool.Execute(context.Background(), map[string]any{
			"url":    "https://example.com/ask",
			"format": "text",
		})
		require.NoError(t, err)
		assert.True(t, result.IsError)
		assert.Contains(t, result.Content, "guardian: blocked")
		assert.Contains(t, result.Content, "action: network")
		assert.Contains(t, result.Content, "rule: decision-ask")
		assert.Contains(t, result.Content, "reason: guardian returned unresolved approval decision")
		assert.Equal(t, 0, requests)
	})

	t.Run("guardian runs before url validation", func(t *testing.T) {
		requests := 0
		decisions := 0

		withGuardian(t, &testGuardian{
			decideFn: func(_ context.Context, req sdk.GuardianRequest) (sdk.GuardianDecision, error) {
				decisions++

				assert.Equal(t, "ftp://example.com", req.Metadata["url"])

				return sdk.GuardianDecision{
					ID:        "decision-invalid-url",
					RequestID: req.ID,
					Action:    sdk.GuardianDecisionBlock,
					Reason:    "invalid url still requires policy check",
				}, nil
			},
		})

		tool := newGuardianTestTool(func(req *http.Request) (*http.Response, error) {
			requests++

			return htmlResponse(req, "<html><body>invalid url</body></html>"), nil
		})

		result, err := tool.Execute(context.Background(), map[string]any{
			"url":    "ftp://example.com",
			"format": "text",
		})
		require.NoError(t, err)
		assert.True(t, result.IsError)
		assert.Contains(t, result.Content, "guardian: blocked")
		assert.Contains(t, result.Content, "reason: invalid url still requires policy check")
		assert.NotContains(t, result.Content, "http:// or https://")
		assert.Equal(t, 1, decisions)
		assert.Equal(t, 0, requests)
	})

	t.Run("missing guardian permits fetch", func(t *testing.T) {
		requests := 0

		withGuardian(t, nil)

		tool := newGuardianTestTool(func(req *http.Request) (*http.Response, error) {
			requests++

			return htmlResponse(req, "<html><body><p>no guardian</p></body></html>"), nil
		})

		result, err := tool.Execute(context.Background(), map[string]any{
			"url":    "https://example.com/no-guardian",
			"format": "text",
		})
		require.NoError(t, err)
		assert.False(t, result.IsError)
		assert.Contains(t, result.Content, "no guardian")
		assert.Equal(t, 1, requests)
	})

	t.Run("guardian error returns tool error", func(t *testing.T) {
		requests := 0

		withGuardian(t, &testGuardian{
			decideFn: func(context.Context, sdk.GuardianRequest) (sdk.GuardianDecision, error) {
				return sdk.GuardianDecision{}, errors.New("policy unavailable")
			},
		})

		tool := newGuardianTestTool(func(req *http.Request) (*http.Response, error) {
			requests++

			return htmlResponse(req, "<html><body>policy error</body></html>"), nil
		})

		result, err := tool.Execute(context.Background(), map[string]any{
			"url":    "https://example.com/error",
			"format": "text",
		})
		require.NoError(t, err)
		assert.True(t, result.IsError)
		assert.Contains(t, result.Content, "guardian: policy unavailable")
		assert.Equal(t, 0, requests)
	})

	t.Run("redirect target requires guardian approval", func(t *testing.T) {
		sourceURL := "https://example.com/start"
		targetURL := "https://redirect.example/path"
		decisions := 0

		withGuardian(t, &testGuardian{
			decideFn: func(_ context.Context, req sdk.GuardianRequest) (sdk.GuardianDecision, error) {
				decisions++

				if req.Metadata["url"] == targetURL {
					return sdk.GuardianDecision{
						ID:        "decision-redirect-block",
						RequestID: req.ID,
						Action:    sdk.GuardianDecisionBlock,
						Reason:    "redirect blocked",
					}, nil
				}

				return sdk.GuardianDecision{
					ID:        fmt.Sprintf("decision-allow-%d", decisions),
					RequestID: req.ID,
					Action:    sdk.GuardianDecisionAllow,
				}, nil
			},
		})

		requests := 0
		tool := newGuardianTestTool(func(req *http.Request) (*http.Response, error) {
			requests++

			if req.URL.String() == targetURL {
				t.Fatal("redirect target should not be fetched after guardian block")
			}

			return &http.Response{
				StatusCode: http.StatusFound,
				Status:     fmt.Sprintf("%d %s", http.StatusFound, http.StatusText(http.StatusFound)),
				Header: http.Header{
					"Location": []string{targetURL},
				},
				Body:    io.NopCloser(strings.NewReader("")),
				Request: req,
			}, nil
		})
		tool.httpClient.CheckRedirect = checkRedirect

		result, err := tool.Execute(context.Background(), map[string]any{
			"url":    sourceURL,
			"format": "text",
		})
		require.NoError(t, err)
		assert.True(t, result.IsError)
		assert.Contains(t, result.Content, "guardian: blocked")
		assert.Contains(t, result.Content, "reason: redirect blocked")
		assert.Equal(t, 2, decisions)
		assert.Equal(t, 1, requests)
	})
}

func TestGuardianRegisteredTopicSetsGuardian(t *testing.T) {
	guardian := &testGuardian{}
	bus := &testBus{}

	withGuardian(t, nil)

	sdk.InvokeBusSubscribers(bus)
	require.NotNil(t, bus.handlers[sdk.GuardianRegisteredTopic])

	require.NoError(t, bus.handlers[sdk.GuardianRegisteredTopic](sdk.Event{
		Topic:   sdk.GuardianRegisteredTopic,
		Payload: guardian,
	}))

	assert.Same(t, guardian, getGuardian())
}

func TestFetchURL_UserAgent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "weave/1.0", r.Header.Get("User-Agent"))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<html><body><p>Hello</p></body></html>`))
	}))
	defer server.Close()

	tool := newTestTool(10000)
	result, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.NoError(t, err)
	assert.Contains(t, result, "Hello")
}

func TestFetchURL_Success(t *testing.T) {
	html := `<html><body><h1>Hello</h1><p>World</p></body></html>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(html))
	}))
	defer server.Close()

	tool := newTestTool(10000)
	result, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.NoError(t, err)
	assert.Contains(t, result, "Hello")
	assert.Contains(t, result, "World")
}

func TestFetchURL_StatusNotOK(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	tool := newTestTool(10000)
	_, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "404")
}

func TestFetchURL_NonUTF8(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte{0x80, 0x81, 0x82})
	}))
	defer server.Close()

	tool := newTestTool(10000)
	result, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.NoError(t, err)
	// Invalid UTF-8 sequences are replaced with the replacement character.
	assert.Contains(t, result, "�")
}

func TestFetchURL_Truncation(t *testing.T) {
	largeHTML := `<html><body><p>` + strings.Repeat("a", 200) + `</p></body></html>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(largeHTML))
	}))
	defer server.Close()

	tool := newTestTool(100)
	result, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.NoError(t, err)
	assert.Contains(t, result, "[...]")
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newGuardianTestTool(roundTrip roundTripFunc) *webfetchTool {
	return &webfetchTool{
		maxSize: 10000,
		httpClient: &http.Client{
			Timeout:   5 * time.Second,
			Transport: roundTrip,
		},
	}
}

func htmlResponse(req *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     fmt.Sprintf("%d %s", http.StatusOK, http.StatusText(http.StatusOK)),
		Header: http.Header{
			"Content-Type": []string{"text/html"},
		},
		Body:    io.NopCloser(strings.NewReader(body)),
		Request: req,
	}
}

type testGuardian struct {
	decideFn func(context.Context, sdk.GuardianRequest) (sdk.GuardianDecision, error)
}

func (g *testGuardian) Decide(ctx context.Context, req sdk.GuardianRequest) (sdk.GuardianDecision, error) {
	if g.decideFn != nil {
		return g.decideFn(ctx, req)
	}

	return sdk.GuardianDecision{RequestID: req.ID, Action: sdk.GuardianDecisionAllow}, nil
}

func (g *testGuardian) Resolve(context.Context, string, sdk.GuardianResolution) error {
	return nil
}

func (g *testGuardian) Snapshot(context.Context) (sdk.GuardianSnapshot, error) {
	return sdk.GuardianSnapshot{}, nil
}

func withGuardian(t *testing.T, guardian sdk.Guardian) {
	t.Helper()

	origGuardian := getGuardian()

	setGuardian(guardian)

	t.Cleanup(func() {
		setGuardian(origGuardian)
	})
}

type testBus struct {
	handlers map[string]sdk.Handler
}

func (b *testBus) Publish(sdk.Event) {}

func (b *testBus) On(topic string, h sdk.Handler) {
	if b.handlers == nil {
		b.handlers = make(map[string]sdk.Handler)
	}

	b.handlers[topic] = h
}

func (b *testBus) OnAll(sdk.Handler) {}

func (b *testBus) Off(sdk.Handler) {}

func (b *testBus) Close() error {
	return nil
}

func TestConvertHTMLToMarkdown(t *testing.T) {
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
			got, err := convertHTMLToMarkdown(tt.html, "")
			require.NoError(t, err)

			for _, want := range tt.mustContain {
				assert.Contains(t, got, want)
			}
		})
	}
}

func TestExtractContent_UnsupportedFormat(t *testing.T) {
	_, err := extractContent("<p>test</p>", "xml", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported format")
}

func TestExtractContent_PlainTextResponse(t *testing.T) {
	content := "# Title\n\nhello <world>"

	got, err := extractResponseContent(content, formatText, "", "text/plain; charset=utf-8")
	require.NoError(t, err)
	assert.Equal(t, content, got)
}

func TestExtractContent_PlainTextMarkdownResponse(t *testing.T) {
	content := "# Title\n\nhello <world>"

	got, err := extractResponseContent(content, formatMarkdown, "", "text/markdown")
	require.NoError(t, err)
	assert.Equal(t, content, got)
}

func TestExtractContent_JSONResponse(t *testing.T) {
	content := `{"name":"repo","private":false}`

	got, err := extractResponseContent(content, formatMarkdown, "", "application/json; charset=utf-8")
	require.NoError(t, err)
	assert.Equal(t, content, got)
}

func TestExtractContent_JSONHTMLResponse(t *testing.T) {
	got, err := extractResponseContent(`{"name":"<repo>"}`, formatHTML, "", "application/json")
	require.NoError(t, err)
	assert.Equal(t, "<html><body><pre>{&#34;name&#34;:&#34;&lt;repo&gt;&#34;}</pre></body></html>", got)
}

func TestExtractContent_VendorJSONResponse(t *testing.T) {
	content := `{"name":"repo"}`

	got, err := extractResponseContent(content, formatText, "", "application/vnd.github+json")
	require.NoError(t, err)
	assert.Equal(t, content, got)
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

func TestFetchURL_ContextCancelled(t *testing.T) {
	// Use an already-canceled context to guarantee a cancellation error.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	tool := newTestTool(1000)

	_, err := tool.fetchURL(ctx, "http://example.com", "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "fetch url")
}

func TestFetchURL_SizeLimit(t *testing.T) {
	largeContent := strings.Repeat("x", 200)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(largeContent))
	}))
	defer server.Close()

	tool := newTestTool(100)
	result, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.NoError(t, err)
	assert.Contains(t, result, "[...]")
}

func TestFetchURL_ExactSizeLimit(t *testing.T) {
	content := strings.Repeat("x", 100)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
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

func TestFetchURL_201Created(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("<html><body><p>created</p></body></html>"))
	}))
	defer server.Close()

	tool := newTestTool(1000)
	result, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.NoError(t, err)
	assert.Equal(t, "created", result)
}

func TestFetchURL_204NoContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	tool := newTestTool(1000)
	result, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.NoError(t, err)
	assert.Empty(t, result)
}

func TestFetchURL_UTF8Truncation(t *testing.T) {
	// Multi-byte UTF-8 characters: each "é" is 2 bytes (0xC3 0xA9).
	// Create content where truncation splits a multi-byte character.
	// Content = 99*a + é + 100*b = 201 bytes total.
	// maxSize=100: LimitReader reads 101 bytes, truncated to 100.
	// Bytes 0-98 are "a", byte 99 is 0xC3 (first byte of é).
	// The truncation splits the 2-byte é, leaving an invalid trailing 0xC3.
	content := strings.Repeat("a", 99) + "é" + strings.Repeat("b", 100)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(content))
	}))
	defer server.Close()

	tool := newTestTool(100)
	result, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.NoError(t, err)
	assert.Contains(t, result, "[...]")
	// The result should be valid UTF-8 (no split multi-byte characters)
	assert.True(t, utf8.ValidString(result), "truncated result must be valid UTF-8")
}

func TestFetchURL_TruncationNoticeWithinMaxSize(t *testing.T) {
	// Content is larger than maxSize bytes of visible text.
	// The truncation notice should not push the total output beyond maxSize.
	content := "<html><body>" + strings.Repeat("x", 100) + "</body></html>"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(content))
	}))
	defer server.Close()

	maxSize := 100
	tool := newTestTool(maxSize)
	result, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.NoError(t, err)
	assert.Contains(t, result, "[...]")
	assert.LessOrEqual(t, len(result), maxSize, "final output must not exceed maxSize")
}

func TestFetchURL_UnsupportedContentType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("png"))
	}))
	defer server.Close()

	tool := newTestTool(1000)
	_, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported content type")
}

func TestFetchURL_JSONSuccess(t *testing.T) {
	content := `[{"name":"README.md","type":"file"}]`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(content))
	}))
	defer server.Close()

	tool := newTestTool(10000)
	result, err := tool.fetchURL(context.Background(), server.URL, "markdown")
	require.NoError(t, err)
	assert.Equal(t, content, result)
}

func TestFetchURL_PlainTextSuccess(t *testing.T) {
	content := "# Title\n\nhello <world>"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(content))
	}))
	defer server.Close()

	tool := newTestTool(10000)
	result, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.NoError(t, err)
	assert.Equal(t, content, result)
}

func TestFetchURL_InvalidRedirectTarget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "ftp://evil.com", http.StatusFound)
	}))
	defer server.Close()

	tool := newTestTool(1000)
	_, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "redirect target invalid")
}

func TestFetchURL_TooManyRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path, http.StatusFound) // #nosec G710 — test server redirect loop
	}))
	defer server.Close()

	// Use a tool with count-only redirect checking to test the redirect limit.
	tool := &webfetchTool{
		maxSize: 1000,
		httpClient: &http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(_ *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}

				return nil
			},
		},
	}
	_, err := tool.fetchURL(context.Background(), server.URL, "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too many redirects")
}

func TestFetchURL_Formats(t *testing.T) {
	html := `<html><body><h1>Title</h1><p>Paragraph with <a href="/link">link</a>.</p></body></html>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(html))
	}))
	defer server.Close()

	t.Run("text format", func(t *testing.T) {
		tool := newTestTool(10000)
		result, err := tool.fetchURL(context.Background(), server.URL, "text")
		require.NoError(t, err)
		assert.Contains(t, result, "Title")
		assert.Contains(t, result, "Paragraph with link")
	})

	t.Run("markdown format", func(t *testing.T) {
		tool := newTestTool(10000)
		result, err := tool.fetchURL(context.Background(), server.URL, "markdown")
		require.NoError(t, err)
		assert.Contains(t, result, "Title")
		assert.Contains(t, result, "Paragraph")
	})

	t.Run("html format", func(t *testing.T) {
		tool := newTestTool(10000)
		result, err := tool.fetchURL(context.Background(), server.URL, "html")
		require.NoError(t, err)
		assert.Contains(t, result, "<html><body>")
		assert.Contains(t, result, "</body></html>")
		assert.Contains(t, result, "<h1>Title</h1>")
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

func TestInit_GetTool_NegativeAndOversizedValues(t *testing.T) {
	mock := &mockConfig{
		extensionConfig: func(_, _ string, target any) error {
			if cfg, ok := target.(*FetchConfig); ok {
				cfg.Timeout = -5
				cfg.MaxSize = 20 * 1024 * 1024 // 20MB, above maxMaxSize
			}

			return nil
		},
	}

	tool, err := sdk.GetTool("webfetch", mock)
	require.NoError(t, err)
	assert.Equal(t, "webfetch", tool.Name())
}

func TestFetchURL_MarkdownSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body><p>hello</p></body></html>"))
	}))
	defer server.Close()

	tool := newTestTool(10000)
	result, err := tool.fetchURL(context.Background(), server.URL, "markdown")
	require.NoError(t, err)
	assert.Contains(t, result, "hello")
}

func TestExecute_EmptyFormat(t *testing.T) {
	tool := newTestTool(10000)
	// Empty format defaults to markdown and is accepted; verify by using
	// a blocked URL so the error comes from URL validation, not format validation.
	result, err := tool.Execute(context.Background(), map[string]any{"url": "http://127.0.0.1", "format": ""})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content, "localhost or loopback")
}

func TestExecute_NonStringFormat(t *testing.T) {
	tool := newTestTool(10000)
	result, err := tool.Execute(context.Background(), map[string]any{"url": "https://example.com", "format": 42})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content, "format must be a string")
}

func TestIsBlockedIP_CGNATAndUnspecified(t *testing.T) {
	tests := []struct {
		name    string
		ip      string
		blocked bool
	}{
		{"CGNAT 100.64.0.1", "100.64.0.1", true},
		{"CGNAT 100.100.0.1", "100.100.0.1", true},
		{"CGNAT 100.127.255.255", "100.127.255.255", true},
		{"CGNAT boundary low", "100.63.255.255", false},
		{"CGNAT boundary high", "100.128.0.1", false},
		{"IPv6 unspecified", "::", true},
		{"IPv4 unspecified", "0.0.0.0", true},
		{"public IP", "8.8.8.8", false},
		{"link-local IPv4", "169.254.1.1", true},
		{"link-local IPv6", "fe80::1", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ip := net.ParseIP(tt.ip)
			require.NotNil(t, ip)
			assert.Equal(t, tt.blocked, isBlockedIP(ip))
		})
	}
}

func TestIsBlockedIP_Multicast(t *testing.T) {
	tests := []struct {
		name    string
		ip      string
		blocked bool
	}{
		{"IPv4 multicast 224.0.0.1", "224.0.0.1", true},
		{"IPv4 multicast 239.255.255.255", "239.255.255.255", true},
		{"IPv6 multicast ff02::1", "ff02::1", true},
		{"IPv6 multicast ff00::1", "ff00::1", true},
		{"public IP", "8.8.8.8", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ip := net.ParseIP(tt.ip)
			require.NotNil(t, ip)
			assert.Equal(t, tt.blocked, isBlockedIP(ip))
		})
	}
}

func TestValidateURL_IPv6ZoneID(t *testing.T) {
	err := validateURL("http://[::1%25eth0]/")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "zone")
}

func TestValidateURL_IPv6Loopback(t *testing.T) {
	tests := []struct {
		name string
		url  string
	}{
		{"IPv6 loopback", "http://[::1]/path"},
		{"IPv6 unspecified", "http://[::]/path"},
		{"CGNAT", "http://100.64.0.1/path"},
		{"link-local IPv4", "http://169.254.1.1/path"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateURL(tt.url)
			require.Error(t, err)
		})
	}
}

func TestIsAllowedContentType_EdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		ct      string
		allowed bool
	}{
		{"empty", "", true},
		{"malformed html prefix", "text/html///", false},
		{"malformed xhtml prefix", "application/xhtml///", false},
		{"text plain", "text/plain", true},
		{"text plain with charset", "text/plain; charset=utf-8", true},
		{"text markdown", "text/markdown", true},
		{"application json", "application/json", true},
		{"application json with charset", "application/json; charset=utf-8", true},
		{"vendor json", "application/vnd.github+json", true},
		{"image png", "image/png", false},
		{"text html with charset", "text/html; charset=utf-8", true},
		{"xhtml with charset", "application/xhtml+xml; charset=utf-8", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.allowed, isAllowedContentType(tt.ct))
		})
	}
}

func TestExtractTextFromHTML_Plaintext(t *testing.T) {
	// <plaintext> is a special HTML element that puts the parser into raw-text mode.
	// Everything after the opening tag is treated as plain text, so removing it
	// eliminates all subsequent content from the DOM.
	html := `<html><body><plaintext>secret content</plaintext><p>visible</p></body></html>`
	got, err := extractTextFromHTML(html)
	require.NoError(t, err)
	assert.NotContains(t, got, "secret content")
	// After removing <plaintext>, the remaining body has no visible text.
	assert.Empty(t, got)
}

func TestIsBlockedIP_PublicIPv6(t *testing.T) {
	ip := net.ParseIP("2001:4860:4860::8888")
	require.NotNil(t, ip)
	assert.False(t, isBlockedIP(ip))
}

func TestIsBlockedIP_IPv4MappedIPv6(t *testing.T) {
	tests := []struct {
		name    string
		ip      string
		blocked bool
	}{
		{"IPv4-mapped loopback", "::ffff:127.0.0.1", true},
		{"IPv4-mapped private", "::ffff:192.168.1.1", true},
		{"IPv4-mapped CGNAT", "::ffff:100.64.0.1", true},
		{"IPv4-mapped public", "::ffff:8.8.8.8", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ip := net.ParseIP(tt.ip)
			require.NotNil(t, ip)
			assert.Equal(t, tt.blocked, isBlockedIP(ip))
		})
	}
}

func TestInit_DialContext_BlockedIP(t *testing.T) {
	tool, err := sdk.GetTool("webfetch", sdk.NoopConfig{})
	require.NoError(t, err)

	wt, ok := tool.(*webfetchTool)
	require.True(t, ok)

	_, err = wt.fetchURL(context.Background(), "http://127.0.0.1:12345/", "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "blocked")
}

func TestInit_DialContext_BlockedPrivateIP(t *testing.T) {
	tool, err := sdk.GetTool("webfetch", sdk.NoopConfig{})
	require.NoError(t, err)

	wt, ok := tool.(*webfetchTool)
	require.True(t, ok)

	_, err = wt.fetchURL(context.Background(), "http://192.168.1.1:12345/", "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "blocked")
}

func TestInit_DialContext_BlockedCGNAT(t *testing.T) {
	tool, err := sdk.GetTool("webfetch", sdk.NoopConfig{})
	require.NoError(t, err)

	wt, ok := tool.(*webfetchTool)
	require.True(t, ok)

	_, err = wt.fetchURL(context.Background(), "http://100.64.0.1:12345/", "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "blocked")
}

func TestInit_DialContext_BlockedUnspecified(t *testing.T) {
	tool, err := sdk.GetTool("webfetch", sdk.NoopConfig{})
	require.NoError(t, err)

	wt, ok := tool.(*webfetchTool)
	require.True(t, ok)

	_, err = wt.fetchURL(context.Background(), "http://[::]:12345/", "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "blocked")
}

func TestInit_DialContext_BlockedHostname(t *testing.T) {
	tool, err := sdk.GetTool("webfetch", sdk.NoopConfig{})
	require.NoError(t, err)

	wt, ok := tool.(*webfetchTool)
	require.True(t, ok)

	_, err = wt.fetchURL(context.Background(), "http://localhost:12345/", "text")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "blocked")
}

func TestValidateURL_EmptyHost(t *testing.T) {
	err := validateURL("http://")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "host")
}

func TestFetchURL_ExtractContentError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<p>test</p>"))
	}))
	defer server.Close()

	tool := newTestTool(1000)
	_, err := tool.fetchURL(context.Background(), server.URL, "xml")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "extract content")
}

func TestAppendTruncationNotice_SmallMaxSize(t *testing.T) {
	// When maxSize is smaller than the minNotice, chosenNotice should be empty.
	result := appendTruncationNotice("hello", 5)
	assert.Equal(t, "hello", result)
	assert.LessOrEqual(t, len(result), 5)
}

// successRoundTripper returns a successful HTTP response with the given body.
type successRoundTripper struct {
	body string
}

func (s *successRoundTripper) RoundTrip(_ *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(s.body)),
		Header:     http.Header{"Content-Type": []string{"text/html"}},
	}, nil
}

func TestExecute_Success(t *testing.T) {
	tool := &webfetchTool{
		maxSize: 10000,
		httpClient: &http.Client{
			Transport: &successRoundTripper{body: "<html><body><p>hello from server</p></body></html>"},
		},
	}
	result, err := tool.Execute(context.Background(), map[string]any{"url": "https://example.com"})
	require.NoError(t, err)
	assert.False(t, result.IsError)
	assert.Contains(t, result.Content, "hello from server")
}
