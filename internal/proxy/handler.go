package proxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/kadragon/apis-data-spcdeinfoservice-cloud-run/internal/cache"
)

// StatusClientClosedRequest mirrors nginx's 499: the client went away before
// the upstream response was ready, so any response body we write is moot.
const StatusClientClosedRequest = 499

func NewClient() *http.Client {
	transport := &http.Transport{
		MaxResponseHeaderBytes: 64 << 10,
		MaxIdleConns:           200,
		MaxIdleConnsPerHost:    200,
		IdleConnTimeout:        90 * time.Second,
		DialContext:            (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		TLSHandshakeTimeout:    3 * time.Second,
		ResponseHeaderTimeout:  10 * time.Second,
	}

	var rt http.RoundTripper = transport

	cacheEnabled := os.Getenv("CACHE_ENABLED")
	if cacheEnabled != "" && cacheEnabled != "true" {
		slog.Warn("cache: unrecognized CACHE_ENABLED", "value", cacheEnabled)
	}
	if cacheEnabled == "true" {
		ttlMin := 10
		if ttlStr := os.Getenv("CACHE_TTL_MINUTES"); ttlStr != "" {
			if val, err := strconv.Atoi(ttlStr); err != nil {
				slog.Warn("cache: invalid CACHE_TTL_MINUTES, using default", "value", ttlStr, "default_min", ttlMin)
			} else if val <= 0 {
				slog.Warn("cache: non-positive CACHE_TTL_MINUTES, using default", "value", val, "default_min", ttlMin)
			} else {
				ttlMin = val
			}
		}
		ttl := time.Duration(ttlMin) * time.Minute
		memCache := cache.NewInMemoryCache(1 * time.Minute)
		rt = NewCachingRoundTripper(transport, memCache, ttl)
		slog.Info("cache enabled", "ttl", ttl.String())
	}

	return &http.Client{
		// Includes DNS, connect, TLS, headers and reading the response body.
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     rt,
	}
}

func NewHandler(baseURL, upstreamPath, serviceKey string, client *http.Client) gin.HandlerFunc {
	if client == nil {
		panic("NewHandler: client must not be nil")
	}
	return func(c *gin.Context) {
		forward(c, client, baseURL+upstreamPath, serviceKey)
	}
}

func forward(c *gin.Context, client *http.Client, endpoint, serviceKey string) {
	q := c.Request.URL.Query()
	for k := range q {
		if strings.EqualFold(k, "serviceKey") {
			q.Del(k)
		}
	}
	q.Set("serviceKey", serviceKey)
	proxyTarget(c, client, endpoint+"?"+q.Encode())
}

func proxyTarget(c *gin.Context, client *http.Client, target string) {
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, target, nil)
	if err != nil {
		slog.Error("build upstream request", "err", "invalid URL", "target", "[redacted]")
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"error":   "Internal Server Error",
			"message": "Failed to build upstream request",
		})
		return
	}
	req.Header.Set("User-Agent", RandomUA())

	resp, err := fetchWithRetry(c.Request.Context(), client, req)
	if err != nil {
		// fetchWithRetry returns the raw context error when the parent context
		// ends during backoff. Map those explicitly instead of a generic 502.
		if errors.Is(err, context.Canceled) {
			c.AbortWithStatusJSON(StatusClientClosedRequest, gin.H{
				"error":   "Client Closed Request",
				"message": "Request canceled by client",
			})
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			c.AbortWithStatusJSON(http.StatusGatewayTimeout, gin.H{
				"error":   "Gateway Timeout",
				"message": "Request timed out",
			})
			return
		}
		var ue *UpstreamError
		if errors.As(err, &ue) {
			errTitle := "Bad Gateway"
			msg := "Unable to process request"
			if ue.IsTimeout {
				errTitle = "Gateway Timeout"
				msg = "Request timed out"
			}
			c.AbortWithStatusJSON(ue.StatusCode, gin.H{"error": errTitle, "message": msg})
			return
		}
		c.AbortWithStatusJSON(http.StatusBadGateway, gin.H{
			"error":   "Bad Gateway",
			"message": "Unable to process request",
		})
		return
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			slog.Error("upstream failure", "target", safeTarget(req), "phase", "close", "err", failureReason(err))
		}
	}()

	// Error pages may echo the entire request URI, including the service key.
	var body io.Reader = resp.Body
	key := req.URL.Query().Get("serviceKey")
	if resp.StatusCode >= 400 {
		const maxError = 64 << 10
		data, readErr := io.ReadAll(io.LimitReader(body, maxError+1))
		if readErr != nil {
			abortBodyRead(c, req, readErr)
			return
		}
		if len(data) > maxError || containsKey(string(data), key) {
			c.AbortWithStatusJSON(resp.StatusCode, gin.H{"error": "Upstream request rejected"})
			return
		}
		body = bytes.NewReader(data)
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" || containsKey(ct, key) {
		ct = "application/xml"
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Header("Content-Type", ct)
	c.Status(resp.StatusCode)

	if _, err := io.Copy(c.Writer, body); err != nil {
		abortBodyRead(c, req, err)
	}
}

func abortBodyRead(c *gin.Context, req *http.Request, err error) {
	slog.Warn("upstream failure", "target", safeTarget(req), "phase", "body", "err", failureReason(err))
	if c.Writer.Written() {
		// The status is committed. Abort instead of completing a truncated response.
		panic(http.ErrAbortHandler)
	}
	c.Header("Content-Type", "application/json")
	c.AbortWithStatusJSON(timeoutStatus(isTimeoutErr(err)), gin.H{"error": "Failed to read upstream response"})
}

func containsKey(value, key string) bool {
	return key != "" && (strings.Contains(value, key) || strings.Contains(value, url.QueryEscape(key)))
}
