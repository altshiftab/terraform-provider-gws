package main

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/altshiftab/utils_go/pkg/http/types/fetch_config"
	altshiftHttpUtils "github.com/altshiftab/utils_go/pkg/http/utils"
)

func TestNewParser(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		arguments []string
		wantDebug bool
		wantErr   bool
	}{
		{name: "no arguments", arguments: nil},
		{name: "debug", arguments: []string{"--debug"}, wantDebug: true},
		{name: "unknown option", arguments: []string{"--verbose"}, wantErr: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var debug bool
			parser := newParser(&debug)
			if err := parser.Validate(); err != nil {
				t.Fatalf("validate: %v", err)
			}

			err := parser.ParseArgs(testCase.arguments)
			if (err != nil) != testCase.wantErr {
				t.Fatalf("parse %v: %v", testCase.arguments, err)
			}
			if debug != testCase.wantDebug {
				t.Errorf("debug = %v, want %v", debug, testCase.wantDebug)
			}
		})
	}
}

// TestNewLogger_MasksCredentials makes the requests the provider makes, with the credentials where
// they carry them, and reads what reached the log.
func TestNewLogger_MasksCredentials(t *testing.T) { //nolint:paralleltest // it sets the default logger, which Fetch logs through
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"secret-issued-token","refresh_token":"secret-issued-refresh","signedJwt":"secret-signed-jwt","expires_in":3600,"token_type":"Bearer"}`))
	}))
	t.Cleanup(server.Close)

	testCases := []struct {
		name        string
		url         string
		contentType string
		body        string
	}{
		{
			name:        "refresh token exchange",
			url:         server.URL + "/token",
			contentType: "application/x-www-form-urlencoded",
			body:        "grant_type=refresh_token&client_id=the-client&client_secret=secret-client&refresh_token=secret-refresh",
		},
		{
			name:        "jwt bearer exchange",
			url:         server.URL + "/token",
			contentType: "application/x-www-form-urlencoded",
			body:        "grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Ajwt-bearer&assertion=secret-assertion",
		},
		{
			name:        "user with a password",
			url:         server.URL + "/admin/directory/v1/users",
			contentType: "application/json",
			body:        `{"primaryEmail":"new@example.com","name":{"givenName":"New"},"password":"secret-password"}`,
		},
		{
			name:        "delegation assertion",
			url:         server.URL + "/v1/projects/-/serviceAccounts/sa@example.iam.gserviceaccount.com:signJwt",
			contentType: "application/json",
			body:        `{"payload":"{\"sub\":\"admin@example.com\"}"}`,
		},
		{name: "token in the query", url: server.URL + "/tokeninfo?access_token=secret-query-token"},
	}

	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	for _, testCase := range testCases {
		var logged bytes.Buffer
		slog.SetDefault(newLogger(&logged))

		options := []fetch_config.Option{fetch_config.WithMethod(http.MethodGet)}
		if testCase.body != "" {
			options = []fetch_config.Option{
				fetch_config.WithMethod(http.MethodPost),
				fetch_config.WithHeaders(map[string]string{"Content-Type": testCase.contentType}),
				fetch_config.WithBody([]byte(testCase.body)),
			}
		}
		if _, _, err := altshiftHttpUtils.Fetch(context.Background(), testCase.url, options...); err != nil {
			t.Fatalf("%s: fetch: %v", testCase.name, err)
		}

		if !strings.Contains(logged.String(), "expires_in") {
			t.Errorf("%s: the fetch was not logged: %s", testCase.name, logged.String())
		}
		if strings.Contains(logged.String(), "secret-") {
			t.Errorf("%s: a credential reached the log: %s", testCase.name, logged.String())
		}
	}
}
