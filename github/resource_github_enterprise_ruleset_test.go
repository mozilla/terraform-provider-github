package github

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/google/go-github/v92/github"
)

func TestEnterpriseRulesetImport(t *testing.T) {
	t.Parallel()

	const response = `{
		"id": 12345,
		"node_id": "RRS_example",
		"name": "Evaluate required workflow",
		"source_type": "Enterprise",
		"source": "example-enterprise",
		"target": "branch",
		"enforcement": "evaluate",
		"bypass_actors": [],
		"conditions": {
			"organization_name": {"include": ["~ALL"], "exclude": []},
			"repository_property": {
				"include": [{"name": "requires_workflow", "property_values": ["true"], "source": "custom"}],
				"exclude": []
			},
			"ref_name": {"include": ["~DEFAULT_BRANCH"], "exclude": []}
		},
		"rules": [{
			"type": "workflows",
			"parameters": {
				"do_not_enforce_on_create": false,
				"workflows": [{
					"repository_id": 123456789,
					"path": ".github/workflows/verify.yml",
					"ref": "refs/heads/main",
					"sha": "abc123"
				}]
			}
		}]
	}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != "/api/v3/enterprises/example-enterprise/rulesets/12345" {
			t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"ruleset-etag"`)
		_, _ = w.Write([]byte(response))
	}))
	defer server.Close()

	var want github.RepositoryRuleset
	if err := json.Unmarshal([]byte(response), &want); err != nil {
		t.Fatal(err)
	}
	meta := &Owner{v3client: mustCreateTestGitHubClient(t, server.URL+"/api/v3/")}
	resource := resourceGithubEnterpriseRuleset()
	data := resource.Data(nil)
	data.SetId("example-enterprise:12345")
	imported, err := resource.Importer.StateContext(t.Context(), data, meta)
	if err != nil {
		t.Fatal(err)
	}
	data = imported[0]
	if diags := resource.ReadContext(t.Context(), data, meta); len(diags) != 0 {
		t.Fatalf("reading imported state: %v", diags)
	}

	for key, expected := range map[string]any{
		"enterprise_slug": "example-enterprise",
		"ruleset_id":      12345,
		"node_id":         "RRS_example",
		"etag":            `"ruleset-etag"`,
	} {
		if got := data.Get(key); got != expected {
			t.Errorf("%s = %v; want %v", key, got, expected)
		}
	}

	request := enterpriseRulesetRequest(data, data.Get("enterprise_slug").(string))
	if request.Name != want.Name || request.Enforcement != want.Enforcement || *request.Target != *want.Target {
		t.Errorf("imported name, target or enforcement differs from the API response: %+v", request)
	}
	if !reflect.DeepEqual(request.Conditions, want.Conditions) {
		t.Errorf("imported conditions = %+v; want %+v", request.Conditions, want.Conditions)
	}
	if !reflect.DeepEqual(request.Rules, want.Rules) {
		t.Errorf("imported rules = %+v; want %+v", request.Rules, want.Rules)
	}
}
