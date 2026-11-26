package provider

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/altshiftab/utils_go/pkg/http/types/fetch_config"
	altshiftHttpUtils "github.com/altshiftab/utils_go/pkg/http/utils"
)

func TestAwaitConsistent(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		notFounds int32
		forbidden bool
		wait      time.Duration
		wantCalls int32
		wantErr   bool
	}{
		{name: "found at once", wait: time.Second, wantCalls: 1},
		{name: "found after two 404s", notFounds: 2, wait: time.Second, wantCalls: 3},
		{name: "another failure is not waited out", forbidden: true, wait: time.Second, wantCalls: 1, wantErr: true},
		{name: "a 404 that lasts is reported", notFounds: 1 << 20, wait: 30 * time.Millisecond, wantErr: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				switch call := calls.Add(1); {
				case testCase.forbidden:
					w.WriteHeader(http.StatusForbidden)
				case call <= testCase.notFounds:
					writeNotFound(w)
				default:
					writeJson(w, map[string]any{})
				}
			}))
			t.Cleanup(server.Close)

			err := awaitConsistentFor(t.Context(), testCase.wait, 5*time.Millisecond, func() error {
				_, _, err := altshiftHttpUtils.Fetch(t.Context(), server.URL, fetch_config.WithHttpClient(server.Client()))
				return err
			})
			if (err != nil) != testCase.wantErr {
				t.Fatalf("err %v", err)
			}
			if testCase.wantCalls != 0 && calls.Load() != testCase.wantCalls {
				t.Errorf("%d calls, want %d", calls.Load(), testCase.wantCalls)
			}
			if testCase.wantErr && !testCase.forbidden && !isNotFound(err) {
				t.Errorf("the error reported is not the 404: %v", err)
			}
		})
	}
}
