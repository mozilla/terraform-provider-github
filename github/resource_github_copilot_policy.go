package github

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

type copilotModelPolicy struct {
	Name  string `json:"model_name"`
	State string `json:"policy_state"`
}

type copilotDefaultAvailability struct {
	State string `json:"policy_state"`
}

type copilotPolicyDocument struct {
	Default *copilotDefaultAvailability `json:"default_availability,omitempty"`
	Models  []copilotModelPolicy        `json:"models,omitempty"`
}

type copilotPolicyScope string

const (
	copilotPolicyEnterprise   copilotPolicyScope = "enterprise"
	copilotPolicyOrganization copilotPolicyScope = "organization"
	copilotPolicyTeam         copilotPolicyScope = "enterprise team"
	copilotPolicyApps         copilotPolicyScope = "enterprise agent apps"
	copilotPolicyFusion       copilotPolicyScope = "enterprise Copilot Fusion"
)

func resourceGithubCopilotPolicy(scope copilotPolicyScope, features bool) *schema.Resource {
	fields := map[string]*schema.Schema{}
	if scope != copilotPolicyOrganization {
		fields["enterprise_slug"] = copilotEnterpriseSchema(true)
	}
	if scope == copilotPolicyTeam {
		fields["team_id"] = &schema.Schema{Type: schema.TypeInt, Required: true, ForceNew: true, ValidateFunc: validation.IntAtLeast(1), Description: "The numeric enterprise team ID."}
	}
	defaultStates := []string{"enabled", "disabled"}
	modelStates := []string{"enabled", "disabled"}
	switch scope {
	case copilotPolicyEnterprise:
		defaultStates = append(defaultStates, "delegate_to_organizations")
		modelStates = append(modelStates, "delegate_to_teams_and_apps", "delegate_to_organizations")
	case copilotPolicyTeam, copilotPolicyApps:
		modelStates = append(modelStates, "optional")
	}
	if features || scope == copilotPolicyEnterprise || scope == copilotPolicyOrganization {
		fields["default_availability"] = &schema.Schema{
			Type: schema.TypeString, Optional: !features, Required: features,
			ValidateFunc: validation.StringInSlice(defaultStates, false),
			Description:  "Default policy state. Supported values are " + strings.Join(defaultStates, ", ") + ".",
		}
	}
	description := "Manages Copilot model policies for an " + string(scope) + "."
	if features {
		description = "Manages the default availability of new Copilot features and clients for an " + string(scope) + "."
	} else {
		models := &schema.Schema{
			Type: schema.TypeMap, Elem: &schema.Schema{Type: schema.TypeString},
			Optional: fields["default_availability"] != nil, Required: fields["default_availability"] == nil,
			Description: "A map of model API names to policy states. Supported values are " + strings.Join(modelStates, ", ") + ".",
		}
		if models.Optional {
			models.AtLeastOneOf = []string{"default_availability", "models"}
		}
		fields["models"] = models
	}

	read := func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
		return readCopilotPolicy(ctx, d, meta.(*Owner), scope, features)
	}
	write := func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
		owner := meta.(*Owner)
		path, id, err := copilotPolicyLocation(d, owner, scope, features)
		if err != nil {
			return diag.FromErr(err)
		}
		var request copilotPolicyDocument
		if value, ok := d.GetOk("default_availability"); ok {
			request.Default = &copilotDefaultAvailability{State: value.(string)}
		}
		if value, ok := d.GetOk("models"); ok {
			for name, value := range value.(map[string]any) {
				state := value.(string)
				if _, validationErrors := validation.StringInSlice(modelStates, false)(state, name); len(validationErrors) != 0 {
					return diag.FromErr(validationErrors[0])
				}
				request.Models = append(request.Models, copilotModelPolicy{Name: name, State: state})
			}
			sort.Slice(request.Models, func(i, j int) bool { return request.Models[i].Name < request.Models[j].Name })
		}
		var response copilotPolicyDocument
		if _, err := copilotRequest(ctx, owner.v3client, http.MethodPatch, path, request, &response); err != nil {
			return diag.FromErr(err)
		}
		d.SetId(id)
		return setCopilotPolicy(d, response, features)
	}

	resource := &schema.Resource{
		Description: description, Schema: fields,
		CreateContext: write, UpdateContext: write, ReadContext: read, DeleteContext: forgetCopilotPolicy,
	}
	if features {
		resource.Importer = &schema.ResourceImporter{StateContext: func(_ context.Context, d *schema.ResourceData, meta any) ([]*schema.ResourceData, error) {
			if scope == copilotPolicyEnterprise {
				if err := d.Set("enterprise_slug", d.Id()); err != nil {
					return nil, err
				}
			} else {
				org, err := copilotOrganization(meta.(*Owner))
				if err != nil {
					return nil, err
				}
				if !strings.EqualFold(org, d.Id()) {
					return nil, fmt.Errorf("import ID %q must match provider organization %q", d.Id(), org)
				}
			}
			return []*schema.ResourceData{d}, nil
		}}
	} else if scope == copilotPolicyEnterprise {
		resource.Importer = &schema.ResourceImporter{StateContext: importEnterpriseCopilotModelPolicies}
	}
	return resource
}

// Seed the managed settings before the first refresh filters the catalog.
func importEnterpriseCopilotModelPolicies(ctx context.Context, d *schema.ResourceData, meta any) ([]*schema.ResourceData, error) {
	if err := d.Set("enterprise_slug", d.Id()); err != nil {
		return nil, err
	}
	owner := meta.(*Owner)
	path, _, err := copilotPolicyLocation(d, owner, copilotPolicyEnterprise, false)
	if err != nil {
		return nil, err
	}
	var response copilotPolicyDocument
	if _, err := copilotRequest(ctx, owner.v3client, http.MethodGet, path, nil, &response); err != nil {
		return nil, err
	}
	if response.Default != nil {
		if err := d.Set("default_availability", response.Default.State); err != nil {
			return nil, err
		}
	}
	models := make(map[string]string)
	for _, model := range response.Models {
		if model.State != "delegate_to_default" {
			models[model.Name] = model.State
		}
	}
	if err := d.Set("models", models); err != nil {
		return nil, err
	}
	return []*schema.ResourceData{d}, nil
}

func copilotPolicyLocation(d *schema.ResourceData, owner *Owner, scope copilotPolicyScope, features bool) (string, string, error) {
	suffix := "copilot/model-policies"
	if features {
		suffix = "copilot/feature-policies"
	}
	if scope == copilotPolicyOrganization {
		org, err := copilotOrganization(owner)
		return copilotOrganizationPath(org, suffix), org, err
	}
	enterprise := d.Get("enterprise_slug").(string)
	id := enterprise
	switch scope {
	case copilotPolicyTeam:
		team := strconv.Itoa(d.Get("team_id").(int))
		suffix = "teams/" + team + "/" + suffix
		id += ":" + team
	case copilotPolicyApps:
		suffix = "copilot/apps/model-policies"
	case copilotPolicyFusion:
		suffix = "copilot/fusion/model-policies"
	}
	return copilotEnterprisePath(enterprise, suffix), id, nil
}

func readCopilotPolicy(ctx context.Context, d *schema.ResourceData, owner *Owner, scope copilotPolicyScope, features bool) diag.Diagnostics {
	path, _, err := copilotPolicyLocation(d, owner, scope, features)
	if err != nil {
		return diag.FromErr(err)
	}
	var response copilotPolicyDocument
	if _, err := copilotRequest(ctx, owner.v3client, http.MethodGet, path, nil, &response); err != nil {
		return diag.FromErr(err)
	}
	return setCopilotPolicy(d, response, features)
}

// The response describes the whole catalog. State only tracks settings explicitly
// managed by this resource, so newly added models do not modify Terraform plans.
func setCopilotPolicy(d *schema.ResourceData, response copilotPolicyDocument, features bool) diag.Diagnostics {
	fields := map[string]any{}
	if _, managed := d.GetOk("default_availability"); features || managed {
		var state any
		if response.Default != nil {
			state = response.Default.State
		}
		fields["default_availability"] = state
	}
	if !features {
		managed := d.Get("models").(map[string]any)
		states := make(map[string]string, len(managed))
		for _, model := range response.Models {
			if _, exists := managed[model.Name]; exists {
				states[model.Name] = model.State
			}
		}
		fields["models"] = states
	}
	return copilotSetFields(d, fields)
}
