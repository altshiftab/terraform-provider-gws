package provider

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/altshiftab/utils_go/pkg/cloud/gws/directory"
	"github.com/altshiftab/utils_go/pkg/cloud/gws/directory/directory_config"
	"github.com/altshiftab/utils_go/pkg/cloud/gws/groups_settings"
	"github.com/altshiftab/utils_go/pkg/cloud/gws/groups_settings/groups_settings_config"
	"github.com/altshiftab/utils_go/pkg/cloud/gws/policies"
	"github.com/altshiftab/utils_go/pkg/cloud/gws/policies/policies_config"
	"github.com/altshiftab/utils_go/pkg/http/types/fetch_config"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// recordedRequest is one request a test server was sent.
type recordedRequest struct {
	method string
	path   string
	query  url.Values
	body   string
}

// recorder answers requests through respond and keeps every request it was sent, so a test can
// read what the provider asked of Google as well as what it made of the answer.
type recorder struct {
	mu       sync.Mutex
	requests []*recordedRequest
	respond  func(w http.ResponseWriter, request *recordedRequest)
}

func (r *recorder) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	body, _ := io.ReadAll(request.Body)
	recorded := &recordedRequest{method: request.Method, path: request.URL.Path, query: request.URL.Query(), body: string(body)}

	r.mu.Lock()
	r.requests = append(r.requests, recorded)
	r.mu.Unlock()

	r.respond(w, recorded)
}

// sent returns the requests made with method to a path ending in suffix.
func (r *recorder) sent(method string, suffix string) []*recordedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()

	var matching []*recordedRequest
	for _, request := range r.requests {
		if request.method == method && strings.HasSuffix(request.path, suffix) {
			matching = append(matching, request)
		}
	}

	return matching
}

func writeNotFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"error":{"code":404,"message":"Resource Not Found"}}`))
}

// testClients starts a server for handler and returns provider data whose clients reach it.
func testClients(t *testing.T, handler http.Handler) (*directory.Client, *groups_settings.Client, *gwsProviderData) {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	baseUrl, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}

	data := &gwsProviderData{
		directoryClient:      directory.NewClient(directory_config.WithBaseUrl(baseUrl)),
		groupsSettingsClient: groups_settings.NewClient(groups_settings_config.WithBaseUrl(baseUrl)),
		policiesClient:       policies.NewClient(policies_config.WithBaseUrl(baseUrl)),
		fetchOption:          fetch_config.WithHttpClient(server.Client()),
	}

	return data.directoryClient, data.groupsSettingsClient, data
}

func resourceSchemaOf(t *testing.T, r resource.Resource) schema.Schema {
	t.Helper()

	resp := &resource.SchemaResponse{}
	r.Schema(t.Context(), resource.SchemaRequest{}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema: %v", resp.Diagnostics)
	}

	return resp.Schema
}

// rawValue builds a raw value for s from strings, bools, int64s, string slices for lists and
// tftypes values by attribute name, with every attribute not named left null.
func rawValue(t *testing.T, s schema.Schema, attributes map[string]any) tftypes.Value {
	t.Helper()

	objectType, ok := s.Type().TerraformType(t.Context()).(tftypes.Object)
	if !ok {
		t.Fatal("schema type is not an object")
	}

	values := make(map[string]tftypes.Value, len(objectType.AttributeTypes))
	for name, attributeType := range objectType.AttributeTypes {
		switch typed := attributes[name].(type) {
		case nil:
			values[name] = tftypes.NewValue(attributeType, nil)
		case tftypes.Value:
			values[name] = typed
		case []string:
			elements := make([]tftypes.Value, 0, len(typed))
			for _, element := range typed {
				elements = append(elements, tftypes.NewValue(tftypes.String, element))
			}
			values[name] = tftypes.NewValue(attributeType, elements)
		case int64:
			values[name] = tftypes.NewValue(attributeType, typed)
		default:
			values[name] = tftypes.NewValue(attributeType, typed)
		}
	}

	return tftypes.NewValue(objectType, values)
}
