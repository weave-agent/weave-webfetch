// Package webfetch provides a weave tool extension for fetching web content.
package webfetch

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	md "github.com/JohannesKaufmann/html-to-markdown"
	"github.com/PuerkitoBio/goquery"
	"github.com/weave-agent/weave/sdk"
)

const (
	paramURL    = "url"
	paramFormat = "format"

	formatText     = "text"
	formatMarkdown = "markdown"
	formatHTML     = "html"

	defaultTimeout = 30
	defaultMaxSize = 100000
	maxMaxSize     = 10 * 1024 * 1024 // 10MB
)

// FetchConfig holds per-tool settings for the webfetch tool.
type FetchConfig struct {
	Timeout int `json:"timeout" default:"30" env:"TIMEOUT"`
	MaxSize int `json:"max_size" default:"100000" env:"MAX_SIZE"`
}

type webfetchTool struct {
	maxSize    int
	httpClient *http.Client
}

var (
	guardianMu sync.RWMutex
	guardian   sdk.Guardian
	requestSeq atomic.Uint64
)

func setGuardian(g sdk.Guardian) {
	guardianMu.Lock()
	guardian = g
	guardianMu.Unlock()
}

func getGuardian() sdk.Guardian {
	guardianMu.RLock()

	g := guardian

	guardianMu.RUnlock()

	return g
}

//nolint:gochecknoinits // SDK pattern requires init() for tool registration.
func init() {
	sdk.OnBusReady(func(bus sdk.Bus) {
		bus.On(sdk.GuardianRegisteredTopic, func(ev sdk.Event) error {
			if g, ok := ev.Payload.(sdk.Guardian); ok {
				setGuardian(g)
			}

			return nil
		})
	})

	sdk.RegisterTool("webfetch", func(_ sdk.Config, _ sdk.PreferenceReader, cfg FetchConfig) (sdk.Tool, error) {
		timeout := cfg.Timeout
		if timeout <= 0 {
			timeout = defaultTimeout
		}

		maxSize := cfg.MaxSize
		if maxSize <= 0 {
			maxSize = defaultMaxSize
		}

		if maxSize > maxMaxSize {
			maxSize = maxMaxSize
		}

		transport := &http.Transport{
			Proxy:                 nil, // Disable proxies to prevent SSRF via proxy-side DNS resolution.
			MaxIdleConns:          100,
			MaxIdleConnsPerHost:   10,
			IdleConnTimeout:       90 * time.Second,
			ForceAttemptHTTP2:     true,
			MaxConnsPerHost:       0,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}

		dialer := &net.Dialer{Timeout: 10 * time.Second}
		transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				host = addr
				port = ""
			}

			// If the address is already an IP, check it directly.
			if ip := net.ParseIP(host); ip != nil {
				if isBlockedIP(ip) {
					return nil, errors.New("blocked IP address")
				}

				return dialer.DialContext(ctx, network, addr)
			}

			// For hostnames, resolve and check all IPs to prevent DNS rebinding.
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, fmt.Errorf("resolve host: %w", err)
			}

			if len(ips) == 0 {
				return nil, fmt.Errorf("no IPs found for host: %s", host)
			}

			// Find the first non-blocked IP. A hostname may resolve to both public
			// and private IPs; we use the first public one to avoid false positives
			// while still preventing SSRF.
			var validIP net.IPAddr

			for _, ip := range ips {
				if !isBlockedIP(ip.IP) {
					validIP = ip
					break
				}
			}

			if validIP.IP == nil {
				return nil, errors.New("blocked IP address")
			}

			// Dial to the validated IP directly to prevent TOCTOU DNS rebinding.
			validatedAddr := net.JoinHostPort(validIP.IP.String(), port)

			return dialer.DialContext(ctx, network, validatedAddr)
		}

		return &webfetchTool{
			maxSize: maxSize,
			httpClient: &http.Client{
				Timeout:       time.Duration(timeout) * time.Second,
				Transport:     transport,
				CheckRedirect: checkRedirect,
			},
		}, nil
	})
}

func (t *webfetchTool) Name() string { return "webfetch" }

func (t *webfetchTool) Definition() sdk.ToolDef {
	return sdk.ToolDef{
		Name:        "webfetch",
		Description: "Fetch content from a URL and return it as text, markdown, or HTML. No API key required.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				paramURL: map[string]any{
					"type":        "string",
					"description": "URL to fetch. Must start with http:// or https://.",
				},
				paramFormat: map[string]any{
					"type":        "string",
					"description": "Output format: text, markdown, or html. Default is markdown.",
					"enum":        []string{formatText, formatMarkdown, formatHTML},
				},
			},
			"required":             []string{paramURL},
			"additionalProperties": false,
		},
	}
}

func newRequestID() string {
	return fmt.Sprintf("webfetch-guardian-%d-%d", time.Now().UnixNano(), requestSeq.Add(1))
}

func guardianURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.User == nil {
		return rawURL
	}

	u.User = nil

	return u.String()
}

func guardianRequest(rawURL string) sdk.GuardianRequest {
	safeURL := guardianURL(rawURL)

	return sdk.GuardianRequest{
		ID:          newRequestID(),
		ToolName:    "webfetch",
		Action:      sdk.GuardianActionNetwork,
		Description: "Fetch URL: " + safeURL,
		Metadata: map[string]any{
			"operation": "fetch",
			paramURL:    safeURL,
		},
	}
}

func checkGuardian(ctx context.Context, rawURL string) *sdk.ToolResult {
	req := guardianRequest(rawURL)

	g := getGuardian()
	if g == nil {
		return nil
	}

	decision, err := g.Decide(ctx, req)
	if err != nil {
		return &sdk.ToolResult{Content: "guardian: " + err.Error(), IsError: true}
	}

	switch decision.Action {
	case sdk.GuardianDecisionAllow:
		return nil
	case sdk.GuardianDecisionBlock:
		return &sdk.ToolResult{Content: formatGuardianBlock(req, decision), IsError: true}
	default:
		decision.Action = sdk.GuardianDecisionBlock
		if decision.Reason == "" {
			decision.Reason = "guardian returned unresolved approval decision"
		}

		return &sdk.ToolResult{Content: formatGuardianBlock(req, decision), IsError: true}
	}
}

func formatGuardianBlock(req sdk.GuardianRequest, decision sdk.GuardianDecision) string {
	var b strings.Builder

	b.WriteString("guardian: blocked")
	b.WriteString("\naction: ")
	b.WriteString(string(req.Action))

	rule := decision.Profile
	if rule == "" {
		rule = decision.MatchedGrantID
	}

	if rule == "" {
		rule = decision.ID
	}

	if rule != "" {
		b.WriteString("\nrule: ")
		b.WriteString(rule)
	}

	if decision.Reason != "" {
		b.WriteString("\nreason: ")
		b.WriteString(decision.Reason)
	}

	return b.String()
}

func (t *webfetchTool) Execute(ctx context.Context, args map[string]any) (sdk.ToolResult, error) {
	rawURL, ok := args[paramURL].(string)
	if !ok || strings.TrimSpace(rawURL) == "" {
		return sdk.ToolResult{Content: "error: url is required and must be non-empty", IsError: true}, nil
	}

	if result := checkGuardian(ctx, rawURL); result != nil {
		return *result, nil
	}

	if err := validateURL(rawURL); err != nil {
		return sdk.ToolResult{Content: fmt.Sprintf("error: %s", err), IsError: true}, nil
	}

	format := formatMarkdown

	if v, ok := args[paramFormat]; ok {
		s, ok := v.(string)
		if !ok {
			return sdk.ToolResult{Content: fmt.Sprintf("error: format must be a string (got %T)", v), IsError: true}, nil
		}

		if s != "" {
			format = s
		}
	}

	if format != formatText && format != formatMarkdown && format != formatHTML {
		return sdk.ToolResult{Content: fmt.Sprintf("error: format must be one of: text, markdown, html (got %q)", format), IsError: true}, nil
	}

	content, err := t.fetchURL(ctx, rawURL, format)
	if err != nil {
		return sdk.ToolResult{Content: fmt.Sprintf("error: %s", err), IsError: true}, nil
	}

	return sdk.ToolResult{Content: content, IsError: false}, nil
}

func isBlockedIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}

	// Block CGNAT range (100.64.0.0/10) — not covered by IsPrivate().
	if ip4 := ip.To4(); ip4 != nil {
		return ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127
	}

	return false
}

func validateURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return errors.New("invalid URL")
	}

	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("url must use http:// or https://")
	}

	if u.Host == "" {
		return errors.New("url must have a host")
	}

	// Block embedded credentials.
	if u.User != nil {
		return errors.New("url must not contain credentials")
	}

	host := u.Hostname()

	// Reject IPv6 zone identifiers which can bypass IP-based checks.
	if strings.Contains(host, "%") {
		return errors.New("url must not contain IPv6 zone identifiers")
	}

	// Block localhost and common loopback names.
	lowerHost := strings.ToLower(host)
	if lowerHost == "localhost" || lowerHost == "127.0.0.1" || lowerHost == "::1" || lowerHost == "0.0.0.0" {
		return errors.New("url must not point to localhost or loopback addresses")
	}

	// Block private, loopback, and link-local IP addresses.
	if ip := net.ParseIP(host); ip != nil {
		if isBlockedIP(ip) {
			return errors.New("url must not point to private or internal IP addresses")
		}
	}

	// Only allow standard HTTP/HTTPS ports (or default).
	port := u.Port()
	if port != "" && port != "80" && port != "443" {
		return errors.New("url must use standard port (80 or 443)")
	}

	return nil
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}

	if err := validateURL(req.URL.String()); err != nil {
		return fmt.Errorf("redirect target invalid: %w", err)
	}

	if result := checkGuardian(req.Context(), req.URL.String()); result != nil {
		return errors.New(result.Content)
	}

	return nil
}

func (t *webfetchTool) fetchURL(ctx context.Context, rawURL, format string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, http.NoBody)
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("User-Agent", "weave/1.0")
	req.Header.Set("Accept", "text/html, application/xhtml+xml, text/plain, text/markdown;q=0.9, */*;q=0.8")

	resp, err := t.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch url: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType != "" && !isAllowedContentType(contentType) {
		return "", fmt.Errorf("unsupported content type: %s", contentType)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(t.maxSize)+1))
	if err != nil {
		return "", fmt.Errorf("read body: %w", err)
	}

	if len(body) == 0 {
		return "", nil
	}

	truncated := len(body) > t.maxSize
	if truncated {
		body = body[:t.maxSize]
	}

	content := string(body)

	if truncated {
		// LimitReader may have cut a multi-byte rune at the boundary.
		// Strip only incomplete trailing bytes, not invalid bytes elsewhere.
		// A valid UTF-8 sequence is at most 4 bytes, so strip at most 3.
		for i := 0; i < utf8.UTFMax-1 && content != ""; i++ {
			r, _ := utf8.DecodeLastRuneInString(content)
			if r != utf8.RuneError {
				break
			}

			content = content[:len(content)-1]
		}
	}

	content = strings.ToValidUTF8(content, "�")

	extracted, err := extractResponseContent(content, format, rawURL, contentType)
	if err != nil {
		return "", fmt.Errorf("extract content: %w", err)
	}

	if truncated {
		return appendTruncationNotice(extracted, t.maxSize), nil
	}

	return extracted, nil
}

func appendTruncationNotice(extracted string, maxSize int) string {
	notice := fmt.Sprintf("\n\n[Raw response truncated to %d bytes before extraction]", maxSize)
	minNotice := "\n\n[...]"

	chosenNotice := notice
	if len(extracted)+len(notice) > maxSize {
		if len(minNotice) < maxSize {
			chosenNotice = minNotice
		} else {
			chosenNotice = ""
		}
	}

	if len(extracted)+len(chosenNotice) > maxSize {
		extracted = extracted[:max(0, maxSize-len(chosenNotice))]
	}

	// Strip incomplete trailing bytes after slicing extracted content.
	for i := 0; i < utf8.UTFMax-1 && extracted != ""; i++ {
		r, _ := utf8.DecodeLastRuneInString(extracted)
		if r != utf8.RuneError {
			break
		}

		extracted = extracted[:len(extracted)-1]
	}

	return extracted + chosenNotice
}

func extractResponseContent(content, format, baseURL, contentType string) (string, error) {
	if isTextLikeContentType(contentType) {
		return extractPlainTextContent(content, format)
	}

	return extractContent(content, format, baseURL)
}

func extractPlainTextContent(content, format string) (string, error) {
	switch format {
	case formatText, formatMarkdown:
		return content, nil
	case formatHTML:
		return "<html><body><pre>" + html.EscapeString(content) + "</pre></body></html>", nil
	default:
		return "", fmt.Errorf("unsupported format: %s", format)
	}
}

func extractContent(htmlContent, format, baseURL string) (string, error) {
	switch format {
	case formatText:
		return extractTextFromHTML(htmlContent)
	case formatMarkdown:
		return convertHTMLToMarkdown(htmlContent, baseURL)
	case formatHTML:
		return extractBodyHTML(htmlContent)
	default:
		return "", fmt.Errorf("unsupported format: %s", format)
	}
}

func extractTextFromHTML(htmlContent string) (string, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlContent))
	if err != nil {
		return "", fmt.Errorf("parse html: %w", err)
	}

	// Remove non-visible and non-content elements.
	doc.Find("script, style, noscript, iframe, canvas, svg, head, meta, link, base, plaintext, template, audio, video, embed, object, datalist").Remove()

	text := doc.Find("body").Text()
	fields := strings.Fields(text)

	return strings.Join(fields, " "), nil
}

func convertHTMLToMarkdown(htmlContent, baseURL string) (string, error) {
	converter := md.NewConverter(baseURL, true, nil)

	markdown, err := converter.ConvertString(htmlContent)
	if err != nil {
		return "", fmt.Errorf("convert to markdown: %w", err)
	}

	return markdown, nil
}

func extractBodyHTML(htmlContent string) (string, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlContent))
	if err != nil {
		return "", fmt.Errorf("parse html: %w", err)
	}

	bodyHTML, err := doc.Find("body").Html()
	if err != nil {
		return "", fmt.Errorf("extract body: %w", err)
	}

	return "<html><body>" + bodyHTML + "</body></html>", nil
}

func isAllowedContentType(contentType string) bool {
	mediaType, ok := parseMediaType(contentType)
	if !ok {
		return false
	}

	return mediaType == "" || isHTMLContentType(mediaType) || isTextLikeMediaType(mediaType)
}

func isTextLikeContentType(contentType string) bool {
	mediaType, ok := parseMediaType(contentType)
	return ok && isTextLikeMediaType(mediaType)
}

func isHTMLContentType(mediaType string) bool {
	return mediaType == "text/html" || mediaType == "application/xhtml+xml"
}

func isTextLikeMediaType(mediaType string) bool {
	return mediaType == "text/plain" ||
		mediaType == "text/markdown" ||
		mediaType == "application/json" ||
		strings.HasSuffix(mediaType, "+json")
}

func parseMediaType(contentType string) (string, bool) {
	contentType = strings.ToLower(contentType)

	if contentType == "" {
		return "", true
	}

	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", false
	}

	return mediaType, true
}
