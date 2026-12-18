package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/structure"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

func resourceGithubEnterpriseCopilotCloudAgentPolicy() *schema.Resource {
	const selected = "enabled_for_selected_orgs"
	write := func(ctx context.Context, d *schema.ResourceData, meta any) (diagnostics diag.Diagnostics) {
		defer func() {
			if diagnostics.HasError() && !d.IsNewResource() {
				// Refresh cannot recover enterprise policy state after an incomplete write.
				d.Partial(true)
			}
		}()
		enterprise := d.Get("enterprise_slug").(string)
		mode := d.Get("policy_state").(string)
		old, _ := d.GetChange("organizations")
		oldOrgs, newOrgs := old.(*schema.Set), d.Get("organizations").(*schema.Set)
		if mode != selected && newOrgs.Len() != 0 {
			return diag.Errorf("organizations requires policy_state %q", selected)
		}
		client := meta.(*Owner).v3client
		path := copilotEnterprisePath(enterprise, "copilot/policies/coding_agent")
		if _, err := copilotRequest(ctx, client, http.MethodPut, path, map[string]string{"policy_state": mode}, nil); err != nil {
			return diag.FromErr(err)
		}
		d.SetId(enterprise)
		if mode == selected && newOrgs.Len() > 0 {
			if _, err := copilotRequest(ctx, client, http.MethodPost, path+"/organizations", map[string][]any{"organizations": newOrgs.List()}, nil); err != nil {
				return diag.FromErr(err)
			}
		}
		if mode == selected {
			if removed := oldOrgs.Difference(newOrgs); removed.Len() != 0 {
				if _, err := copilotRequest(ctx, client, http.MethodDelete, path+"/organizations", map[string][]any{"organizations": removed.List()}, nil); err != nil {
					return diag.FromErr(err)
				}
			}
		}
		return nil
	}
	return &schema.Resource{
		Description: "Sets the enterprise Copilot cloud agent rollout policy. GitHub documents write operations only for the enterprise policy and its selected organizations.",
		Schema: map[string]*schema.Schema{
			"enterprise_slug": copilotEnterpriseSchema(true),
			"policy_state": {
				Type: schema.TypeString, Required: true,
				ValidateFunc: validation.StringInSlice([]string{"enabled_for_all_orgs", "disabled_for_all_orgs", selected, "configured_by_org_admins"}, false),
				Description:  "Enterprise rollout mode.",
			},
			"organizations": {
				Type: schema.TypeSet, Optional: true, Set: caseInsensitiveHash, Elem: &schema.Schema{Type: schema.TypeString, ValidateFunc: validation.StringIsNotWhiteSpace},
				Description: "Organization logins to grant access in selected mode. Existing organizations outside this resource's state are unmanaged.",
			},
		},
		CreateContext: write, UpdateContext: write, DeleteContext: forgetCopilotPolicy,
		ReadContext: func(context.Context, *schema.ResourceData, any) diag.Diagnostics { return nil },
	}
}

func resourceGithubOrganizationCopilotCloudAgentPermissions() *schema.Resource {
	read := func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
		owner := meta.(*Owner)
		org, err := copilotOrganization(owner)
		if err != nil {
			return diag.FromErr(err)
		}
		path := copilotOrganizationPath(org, "copilot/coding-agent/permissions")
		var settings struct {
			Mode string `json:"enabled_repositories"`
		}
		if _, err := copilotRequest(ctx, owner.v3client, http.MethodGet, path, nil, &settings); err != nil {
			return diag.FromErr(err)
		}
		ids := []int64{}
		if settings.Mode == "selected" {
			for page := 1; page > 0; {
				var result struct {
					Repositories []struct {
						ID int64 `json:"id"`
					} `json:"repositories"`
				}
				resp, err := copilotRequest(ctx, owner.v3client, http.MethodGet, path+"/repositories?per_page=100&page="+strconv.Itoa(page), nil, &result)
				if err != nil {
					return diag.FromErr(err)
				}
				for _, repository := range result.Repositories {
					ids = append(ids, repository.ID)
				}
				page = resp.NextPage
			}
		}
		return copilotSetFields(d, map[string]any{"enabled_repositories": settings.Mode, "repository_ids": ids})
	}
	write := func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
		owner := meta.(*Owner)
		org, err := copilotOrganization(owner)
		if err != nil {
			return diag.FromErr(err)
		}
		path := copilotOrganizationPath(org, "copilot/coding-agent/permissions")
		mode := d.Get("enabled_repositories").(string)
		repos := d.Get("repository_ids").(*schema.Set).List()
		if mode != "selected" && len(repos) != 0 {
			return diag.Errorf("repository_ids requires enabled_repositories to be selected")
		}
		if _, err := copilotRequest(ctx, owner.v3client, http.MethodPut, path, map[string]string{"enabled_repositories": mode}, nil); err != nil {
			return diag.FromErr(err)
		}
		d.SetId(org)
		if mode == "selected" {
			if _, err := copilotRequest(ctx, owner.v3client, http.MethodPut, path+"/repositories", map[string][]any{"selected_repository_ids": append([]any{}, repos...)}, nil); err != nil {
				return diag.FromErr(err)
			}
		}
		return read(ctx, d, meta)
	}
	return &schema.Resource{
		Description: "Manages which organization repositories can use Copilot cloud agent.",
		Schema: map[string]*schema.Schema{
			"enabled_repositories": {
				Type: schema.TypeString, Required: true, ValidateFunc: validation.StringInSlice([]string{"all", "selected", "none"}, false),
				Description: "Repository access mode.",
			},
			"repository_ids": {
				Type: schema.TypeSet, Optional: true, Elem: &schema.Schema{Type: schema.TypeInt, ValidateFunc: validation.IntAtLeast(1)},
				Description: "Complete set of selected repository IDs.",
			},
		},
		ReadContext: read, CreateContext: write, UpdateContext: write, DeleteContext: forgetCopilotPolicy,
		Importer: &schema.ResourceImporter{StateContext: func(_ context.Context, d *schema.ResourceData, meta any) ([]*schema.ResourceData, error) {
			org, err := copilotOrganization(meta.(*Owner))
			if err != nil {
				return nil, err
			}
			if !strings.EqualFold(d.Id(), org) {
				return nil, fmt.Errorf("import ID %q must match provider organization %q", d.Id(), org)
			}
			d.SetId(org)
			return []*schema.ResourceData{d}, nil
		}},
	}
}

type copilotCustomAgentSource struct {
	Organization *struct {
		ID    int    `json:"id"`
		Login string `json:"login"`
	} `json:"organization"`
	Repository *struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
}

func resourceGithubEnterpriseCopilotCustomAgentSource() *schema.Resource {
	path := func(slug string) string { return copilotEnterprisePath(slug, "copilot/custom-agents/source") }
	read := func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
		slug := d.Id()
		var source copilotCustomAgentSource
		if _, err := copilotRequest(ctx, meta.(*Owner).v3client, http.MethodGet, path(slug), nil, &source); err != nil {
			return diag.FromErr(err)
		}
		if source.Organization == nil {
			d.SetId("")
			return nil
		}
		repository := ""
		if source.Repository != nil {
			repository = source.Repository.FullName
		}
		return copilotSetFields(d, map[string]any{
			"enterprise_slug": slug, "organization_id": source.Organization.ID,
			"organization_login": source.Organization.Login, "repository_full_name": repository,
		})
	}
	write := func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
		slug := d.Get("enterprise_slug").(string)
		payload := map[string]any{"organization_id": d.Get("organization_id"), "create_ruleset": false}
		if _, err := copilotRequest(ctx, meta.(*Owner).v3client, http.MethodPut, path(slug), payload, nil); err != nil {
			return diag.FromErr(err)
		}
		d.SetId(slug)
		return read(ctx, d, meta)
	}
	return &schema.Resource{
		Description: "Selects the enterprise source organization for Copilot custom agents and managed client settings.",
		Schema: map[string]*schema.Schema{
			"enterprise_slug":      copilotEnterpriseSchema(true),
			"organization_id":      {Type: schema.TypeInt, Required: true, ValidateFunc: validation.IntAtLeast(1), Description: "Numeric ID of the source organization."},
			"organization_login":   {Type: schema.TypeString, Computed: true, Description: "Login of the source organization."},
			"repository_full_name": {Type: schema.TypeString, Computed: true, Description: "Full name of the source repository."},
		},
		ReadContext: read, CreateContext: write, UpdateContext: write,
		Importer: &schema.ResourceImporter{StateContext: schema.ImportStatePassthroughContext},
		DeleteContext: func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
			if _, err := copilotRequest(ctx, meta.(*Owner).v3client, http.MethodDelete, path(d.Id()), nil, nil); err != nil && !copilotNotFound(err) {
				return diag.FromErr(err)
			}
			d.SetId("")
			return nil
		},
	}
}

func resourceGithubTeamCopilotCustomizations() *schema.Resource {
	request := func(ctx context.Context, d *schema.ResourceData, meta any, method string) diag.Diagnostics {
		owner := meta.(*Owner)
		org, err := copilotOrganization(owner)
		if err != nil {
			return diag.FromErr(err)
		}
		team := d.Get("team_slug").(string)
		if method == http.MethodGet {
			team = d.Id()
		}
		var requestBody any
		if method == http.MethodPut {
			requestBody = json.RawMessage(d.Get("customizations_json").(string))
		}
		var response json.RawMessage
		path := copilotOrganizationPath(org, "teams/"+url.PathEscape(team)+"/copilot/customizations")
		_, err = copilotRequest(ctx, owner.v3client, method, path, requestBody, &response)
		if (method == http.MethodGet && copilotNotFound(err)) || (method == http.MethodDelete && err == nil) {
			d.SetId("")
			return nil
		}
		if err != nil {
			return diag.FromErr(err)
		}
		document, err := structure.NormalizeJsonString(string(response))
		if err != nil {
			return diag.FromErr(err)
		}
		d.SetId(team)
		return copilotSetFields(d, map[string]any{"team_slug": team, "customizations_json": document})
	}
	return &schema.Resource{
		Description: "Manages the complete GitHub-hosted Copilot customization document for an organization team.",
		Importer:    &schema.ResourceImporter{StateContext: schema.ImportStatePassthroughContext},
		Schema: map[string]*schema.Schema{
			"team_slug": {Type: schema.TypeString, Required: true, ForceNew: true, ValidateFunc: validation.StringIsNotWhiteSpace, Description: "Slug of the organization team."},
			"customizations_json": {
				Type: schema.TypeString, Required: true, ValidateFunc: validation.StringIsJSON,
				StateFunc:   func(v any) string { result, _ := structure.NormalizeJsonString(v); return result },
				Description: "Copilot customization document containing plugin assignments and marketplaces.",
			},
		},
		ReadContext: func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
			return request(ctx, d, meta, http.MethodGet)
		},
		CreateContext: func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
			return request(ctx, d, meta, http.MethodPut)
		},
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
			return request(ctx, d, meta, http.MethodPut)
		},
		DeleteContext: func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
			return request(ctx, d, meta, http.MethodDelete)
		},
	}
}
