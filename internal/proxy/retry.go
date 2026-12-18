package proxy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"time"
)

const MaxRetries = 1

// BackoffBaseMs is a var so tests can override it without timing flakiness.
var BackoffBaseMs = 1000

type UpstreamError struct {
	Message    string
	StatusCode int
	IsTimeout  bool
}

func (e *UpstreamError) Error() string { return e.Message }

// fetchWithRetry retries on network errors and 5xx responses.
func fetchWithRetry(parent context.Context, client *http.Client, baseReq *http.Request) (*http.Response, error) {
	var lastErr error

	for attempt := 0; attempt <= MaxRetries; attempt++ {
		var phase atomic.Value
		phase.Store("dial")
		trace := &httptrace.ClientTrace{
			TLSHandshakeStart:    func() { phase.Store("tls") },
			GotConn:              func(httptrace.GotConnInfo) { phase.Store("headers") },
			GotFirstResponseByte: func() { phase.Store("response") },
		}
		req := baseReq.Clone(httptrace.WithClientTrace(parent, trace))
		log := slog.With("target", safeTarget(req), "attempt", attempt+1)

		resp, err := client.Do(req)
		switch {
		case err != nil:
			log.Warn("upstream failure", "phase", phase.Load(), "err", failureReason(err))
			if parent.Err() != nil {
				return nil, parent.Err()
			}
			isTimeout := isTimeoutErr(err)
			msg := failureReason(err)
			if isTimeout {
				msg = "Request timed out"
			}
			lastErr = &UpstreamError{
				Message:    msg,
				StatusCode: timeoutStatus(isTimeout),
				IsTimeout:  isTimeout,
			}
		case resp.StatusCode >= 300 && resp.StatusCode < 400:
			log.Warn("upstream failure", "phase", "redirect", "status", resp.StatusCode)
			_ = resp.Body.Close()
			return nil, &UpstreamError{Message: "Unexpected redirect", StatusCode: http.StatusBadGateway}
		case resp.StatusCode < 500:
			if resp.StatusCode >= 400 {
				log.Warn("upstream failure", "phase", "response", "status", resp.StatusCode)
			}
			return resp, nil
		default:
			log.Warn("upstream failure", "phase", "response", "status", resp.StatusCode)
			// Do not wait for an unbounded error body before retrying.
			_ = resp.Body.Close()
			lastErr = &UpstreamError{
				Message:    fmt.Sprintf("upstream returned %d", resp.StatusCode),
				StatusCode: http.StatusBadGateway,
			}
		}

		if attempt < MaxRetries {
			backoff := time.Duration(BackoffBaseMs*(1<<attempt)) * time.Millisecond
			select {
			case <-time.After(backoff):
			case <-parent.Done():
				return nil, parent.Err()
			}
		}
	}

	return nil, lastErr
}

// Never stringify arbitrary transport errors: even a nested error may
// include the request URL, a response header, or other sensitive text.
func failureReason(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case isTimeoutErr(err):
		return "timeout"
	default:
		if cause := errors.Unwrap(err); cause != nil {
			err = cause
		}
		return fmt.Sprintf("%T", err)
	}
}

func safeTarget(req *http.Request) string {
	return req.URL.Scheme + "://" + req.URL.Host + req.URL.Path
}

func isTimeoutErr(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func timeoutStatus(isTimeout bool) int {
	if isTimeout {
		return http.StatusGatewayTimeout
	}
	return http.StatusBadGateway
}
