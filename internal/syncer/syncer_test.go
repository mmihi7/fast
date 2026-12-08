package syncer

import (
	"errors"
	"fmt"
	"testing"
)

func TestIsRetryable(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"transport", &uploadError{err: errors.New("dial tcp: connection refused"), retryable: true}, true},
		{"server 503", &uploadError{err: fmt.Errorf("server returned 503"), retryable: true}, true},
		{"server 401", &uploadError{err: fmt.Errorf("server returned 401"), retryable: false}, false},
		{"unknown error", errors.New("boom"), true},
		{"wrapped permanent", fmt.Errorf("upload: %w", &uploadError{err: errors.New("bad"), retryable: false}), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isRetryable(tc.err); got != tc.want {
				t.Fatalf("isRetryable(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
