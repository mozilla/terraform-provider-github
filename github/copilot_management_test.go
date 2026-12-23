package github

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

func TestCopilotSeatReadDistinguishesDirectFromInherited(t *testing.T) {
	t.Parallel()

	const path = "/enterprises/example/copilot/billing/seats"
	var hasDirectSeat atomic.Bool
	hasDirectSeat.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != path || req.Header.Get("X-GitHub-Api-Version") != copilotAPIVersion {
			t.Errorf("unexpected request %s %s", req.Method, req.URL)
			http.NotFound(w, req)
			return
		}
		switch req.URL.Query().Get("page") {
		case "1":
			w.Header().Set("Link", fmt.Sprintf("<http://%s%s?page=2>; rel=\"next\"", req.Host, path))
			_, _ = io.WriteString(w, `{"total_seats":1,"seats":[{"assignee":{"login":"octocat"},"organization":{"login":"example-org"}}]}`)
		case "2":
			if hasDirectSeat.Load() {
				_, _ = io.WriteString(w, `{"total_seats":1,"seats":[{"assignee":{"login":"OCTOCAT"},"organization":null,"assigning_team":null}]}`)
				return
			}
			_, _ = io.WriteString(w, `{"total_seats":1,"seats":[{"assignee":{"login":"octocat"},"assigning_team":{"name":"Platform"}},{"assignee":{"login":"octocat"},"pending_cancellation_date":"2026-12-31"}]}`)
		default:
			t.Errorf("unexpected page %s", req.URL)
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(server.Close)
	owner := &Owner{v3client: mustCreateTestGitHubClient(t, server.URL+"/")}
	r := resourceGithubCopilotSeat(true, false)
	d := schema.TestResourceDataRaw(t, r.Schema, map[string]any{"enterprise_slug": "example", "username": "octocat"})
	d.SetId("example:octocat")

	if diags := r.ReadContext(t.Context(), d, owner); diags.HasError() || d.Id() != "example:octocat" {
		t.Fatalf("active seat: ID = %q, diagnostics = %v", d.Id(), diags)
	}
	hasDirectSeat.Store(false)
	if diags := r.ReadContext(t.Context(), d, owner); diags.HasError() || d.Id() != "" {
		t.Fatalf("cancelled seat: ID = %q, diagnostics = %v", d.Id(), diags)
	}
}

func TestEnterpriseCopilotModelPolicyReadTracksConfiguredModels(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/enterprises/example/copilot/model-policies" {
			t.Errorf("unexpected endpoint %s", req.URL)
			http.NotFound(w, req)
			return
		}
		switch req.Method {
		case http.MethodPatch:
			var document copilotPolicyDocument
			if err := json.NewDecoder(req.Body).Decode(&document); err != nil {
				t.Errorf("could not decode PATCH: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if document.Default != nil || len(document.Models) != 1 || document.Models[0] != (copilotModelPolicy{Name: "model-a", State: "enabled"}) {
				t.Errorf("unexpected PATCH body: %#v", document)
			}
			_, _ = io.WriteString(w, `{"default_availability":{"policy_state":"enabled"},"models":[{"model_name":"model-a","policy_state":"enabled"},{"model_name":"unmanaged","policy_state":"enabled"}]}`)
		case http.MethodGet:
			_, _ = io.WriteString(w, `{"default_availability":{"policy_state":"enabled"},"models":[{"model_name":"model-a","policy_state":"disabled"},{"model_name":"unmanaged","policy_state":"enabled"}]}`)
		default:
			t.Errorf("unexpected method: %s", req.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(server.Close)
	meta := &Owner{v3client: mustCreateTestGitHubClient(t, server.URL+"/")}
	r := resourceGithubCopilotPolicy(copilotPolicyEnterprise, false)
	d := schema.TestResourceDataRaw(t, r.Schema, map[string]any{"enterprise_slug": "example", "models": map[string]any{"model-a": "enabled"}})

	if diags := r.CreateContext(t.Context(), d, meta); diags.HasError() {
		t.Fatalf("create: %v", diags)
	}
	if diags := r.ReadContext(t.Context(), d, meta); diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if models := d.Get("models"); !reflect.DeepEqual(models, map[string]any{"model-a": "disabled"}) {
		t.Errorf("unexpected managed models: %#v", models)
	}
	if availability := d.Get("default_availability"); availability != "" {
		t.Errorf("unmanaged default was added to state: %v", availability)
	}
}

func TestEnterpriseAICreditBudgetReadsUserExpiryFromListing(t *testing.T) {
	t.Parallel()

	const base = "/enterprises/example/settings/billing/budgets"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.Method + " " + req.URL.Path {
		case "GET " + base + "/budget-1":
			_, _ = io.WriteString(w, `{"id":"budget-1","budget_scope":"user","budget_entity_name":"","budget_amount":50,"budget_product_sku":"ai_credits","prevent_further_usage":true}`)
		case "GET " + base:
			if got := req.URL.Query().Get("scope"); got != "user" {
				t.Errorf("budget scope filter = %q", got)
			}
			_, _ = io.WriteString(w, `{"budgets":[{"id":"budget-1","user":"octocat","expires_at":"2027-05-01"}],"has_next_page":false}`)
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL)
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(server.Close)
	meta := &Owner{v3client: mustCreateTestGitHubClient(t, server.URL+"/")}
	r := resourceGithubEnterpriseAICreditBudget()
	d := schema.TestResourceDataRaw(t, r.Schema, nil)
	d.SetId("example:budget-1")

	if diags := r.ReadContext(t.Context(), d, meta); diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if d.Get("username") != "octocat" || d.Get("expires_at") != "2027-05-01" {
		t.Errorf("username = %v, expires_at = %v", d.Get("username"), d.Get("expires_at"))
	}
}

func TestEnterpriseCopilotCloudAgentSelectedRollout(t *testing.T) {
	t.Parallel()

	const policyPath = "/enterprises/example/copilot/policies/coding_agent"
	requests := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- req.Method + " " + req.URL.Path + " " + string(body)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	owner := &Owner{v3client: mustCreateTestGitHubClient(t, server.URL+"/")}
	r := resourceGithubEnterpriseCopilotCloudAgentPolicy()
	d := schema.TestResourceDataRaw(t, r.Schema, map[string]any{
		"enterprise_slug": "example", "policy_state": "enabled_for_selected_orgs", "organizations": []any{"example-org"},
	})

	if diags := r.CreateContext(t.Context(), d, owner); diags.HasError() {
		t.Fatalf("create: %v", diags)
	}
	if diags := r.ReadContext(t.Context(), d, owner); diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if d.Id() != "example" {
		t.Fatalf("unexpected rollout ID %q", d.Id())
	}
	close(requests)
	var got []string
	for request := range requests {
		got = append(got, request)
	}
	want := []string{
		"PUT " + policyPath + " {\"policy_state\":\"enabled_for_selected_orgs\"}\n",
		"POST " + policyPath + "/organizations {\"organizations\":[\"example-org\"]}\n",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("requests:\n%q\nwant:\n%q", got, want)
	}
}

func TestEnterpriseCopilotModelPolicyImport(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != "/enterprises/example/copilot/model-policies" {
			t.Errorf("unexpected request: %s %s", req.Method, req.URL)
			http.NotFound(w, req)
			return
		}
		_, _ = io.WriteString(w, `{
			"default_availability":{"policy_state":"disabled"},
			"models":[
				{"model_name":"model-4.5","policy_state":"disabled"},
				{"model_name":"model-b","policy_state":"delegate_to_organizations"},
				{"model_name":"model-c","policy_state":"delegate_to_default"}
			]
		}`)
	}))
	t.Cleanup(server.Close)
	meta := &Owner{v3client: mustCreateTestGitHubClient(t, server.URL+"/")}
	r := resourceGithubCopilotPolicy(copilotPolicyEnterprise, false)
	d := r.Data(nil)
	d.SetId("example")
	imported, err := r.Importer.StateContext(t.Context(), d, meta)
	if err != nil {
		t.Fatal(err)
	}
	d = imported[0]
	if d.Id() != "example" || d.Get("enterprise_slug") != "example" {
		t.Fatalf("unexpected imported enterprise: %v", d.State())
	}
	if diags := r.ReadContext(t.Context(), d, meta); diags.HasError() {
		t.Fatal(diags)
	}
	if got := d.Get("default_availability"); got != "disabled" {
		t.Errorf("unexpected default: %v", got)
	}
	want := map[string]any{"model-4.5": "disabled", "model-b": "delegate_to_organizations"}
	if got := d.Get("models"); !reflect.DeepEqual(got, want) {
		t.Errorf("imported models: got %#v, want %#v", got, want)
	}
}
