// transient_test.go tests how errors from GitHub calls are classified: whether transient, and which HTTP status.

package githubclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// errResponse returns a GitHub error response with the given HTTP status.
func errResponse(status int) *github.ErrorResponse {
	return &github.ErrorResponse{Response: &http.Response{StatusCode: status}}
}

func TestIsTransient(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	dial := &url.Error{Op: "Get", URL: "https://api.github.com", Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}
	rate := &github.RateLimitError{Response: &http.Response{StatusCode: http.StatusForbidden}}
	abuse := &github.AbuseRateLimitError{Response: &http.Response{StatusCode: http.StatusForbidden}}

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"502", errResponse(502), true},
		{"503", errResponse(503), true},
		{"dial url error", dial, true},
		{"bare deadline", context.DeadlineExceeded, true},
		{"url error wrapping deadline", &url.Error{Op: "Get", Err: context.DeadlineExceeded}, true},
		{"wrapped 502", fmt.Errorf("x: %w", errResponse(502)), true},
		{"wrapped dial", fmt.Errorf("x: %w", dial), true},
		{"wrapped deadline", fmt.Errorf("x: %w", context.DeadlineExceeded), true},
		{"wrapped url deadline", fmt.Errorf("x: %w", &url.Error{Err: context.DeadlineExceeded}), true},
		{"404", errResponse(404), false},
		{"422", errResponse(422), false},
		{"403", errResponse(403), false},
		{"rate limit", rate, false},
		{"wrapped rate limit", fmt.Errorf("x: %w", rate), false},
		{"abuse rate limit", abuse, false},
		{"bare canceled", context.Canceled, false},
		{"url error wrapping canceled", &url.Error{Op: "Get", Err: context.Canceled}, false},
		{"url parse error", &url.Error{Op: "parse", URL: "repos/%zz", Err: errors.New("invalid URL escape")}, false},
		{"unknown authority", &url.Error{Op: "Get", Err: &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}}, false},
		{"hostname mismatch", fmt.Errorf("x: %w", &url.Error{Op: "Get", Err: x509.HostnameError{Host: "h"}}), false},
		{"invalid certificate", &url.Error{Op: "Get", Err: x509.CertificateInvalidError{Reason: x509.Expired}}, false},
		{"plain", errors.New("boom"), false},
		{"nil", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := IsTransient(tt.err); got != tt.want {
				t.Errorf("IsTransient(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestStatusCode(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want int
	}{
		{"422", errResponse(http.StatusUnprocessableEntity), http.StatusUnprocessableEntity},
		{"wrapped 403", fmt.Errorf("x: %w", errResponse(http.StatusForbidden)), http.StatusForbidden},
		{"response without an http response", &github.ErrorResponse{Message: "m"}, 0},
		{"rate limit carrying a 403", &github.RateLimitError{Response: &http.Response{StatusCode: http.StatusForbidden}}, 0},
		{"transport failure", &url.Error{Op: "Get", Err: errors.New("connection refused")}, 0},
		{"nil", nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := StatusCode(tt.err); got != tt.want {
				t.Errorf("StatusCode(%v) = %d; want %d", tt.err, got, tt.want)
			}
		})
	}
}
