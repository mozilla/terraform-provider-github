package github

import (
	"context"
	"fmt"
	"regexp"
	"strconv"

	"github.com/google/go-github/v92/github"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

var enterpriseRulesetSlug = regexp.MustCompile(`^[a-zA-Z0-9-]+$`)

func resourceGithubEnterpriseRuleset() *schema.Resource {
	// The organization resource constructs a fresh schema for each call.
	fields := resourceGithubOrganizationRuleset().Schema
	fields["enterprise_slug"] = &schema.Schema{
		Type:             schema.TypeString,
		Required:         true,
		ForceNew:         true,
		ValidateDiagFunc: validation.ToDiagFunc(validation.StringMatch(enterpriseRulesetSlug, "must be a GitHub enterprise slug")),
		Description:      "The slug of the enterprise that owns the ruleset.",
	}
	fields["conditions"].Description = "Selects organizations and repositories for the ruleset. Branch and tag targets also select refs."
	conditions := fields["conditions"].Elem.(*schema.Resource).Schema
	delete(conditions, "repository_id")
	conditions["repository_name"].ConflictsWith = []string{"conditions.0.repository_property"}
	conditions["repository_property"].ConflictsWith = []string{"conditions.0.repository_name"}
	for _, name := range []string{"repository_name", "repository_property"} {
		conditions[name].AtLeastOneOf = []string{"conditions.0.repository_name", "conditions.0.repository_property"}
	}
	conditions["organization_id"] = &schema.Schema{
		Type:        schema.TypeList,
		Optional:    true,
		Elem:        &schema.Schema{Type: schema.TypeInt},
		Description: "The IDs of the organizations to target.",
	}
	conditions["organization_name"] = &schema.Schema{
		Type:        schema.TypeList,
		Optional:    true,
		MaxItems:    1,
		Description: "Targets organizations that match the specified name patterns.",
		Elem: &schema.Resource{Schema: map[string]*schema.Schema{
			"include": {
				Type:        schema.TypeList,
				Required:    true,
				Elem:        &schema.Schema{Type: schema.TypeString},
				Description: "Organization names or patterns to include. Use `~ALL` for all organizations or `~EMUS` for enterprise managed user accounts.",
			},
			"exclude": {
				Type:        schema.TypeList,
				Required:    true,
				Elem:        &schema.Schema{Type: schema.TypeString},
				Description: "Organization names or patterns to exclude.",
			},
		}},
	}
	conditions["organization_property"] = enterpriseRulesetOrganizationPropertySchema(conditions["repository_property"])
	for _, name := range []string{"organization_id", "organization_name", "organization_property"} {
		conditions[name].AtLeastOneOf = []string{"conditions.0.organization_id", "conditions.0.organization_name", "conditions.0.organization_property"}
	}
	conditions["organization_id"].ConflictsWith = []string{"conditions.0.organization_name", "conditions.0.organization_property"}
	conditions["organization_name"].ConflictsWith = []string{"conditions.0.organization_id", "conditions.0.organization_property"}
	conditions["organization_property"].ConflictsWith = []string{"conditions.0.organization_id", "conditions.0.organization_name"}

	rules := fields["rules"].Elem.(*schema.Resource).Schema
	rules["repository_transfer"].Description = "Only allow actors with bypass permission to transfer repositories out of the enterprise. Only valid for the `repository` target."
	workflows := rules["required_workflows"].Elem.(*schema.Resource).Schema
	workflow := workflows["required_workflow"].Elem.(*schema.Resource).Schema
	workflow["ref"].Default = nil
	workflow["sha"] = &schema.Schema{
		Type:        schema.TypeString,
		Optional:    true,
		Description: "The commit SHA of the workflow file to use.",
	}
	actors := fields["bypass_actors"].Elem.(*schema.Resource).Schema
	actorTypes := []string{"Integration", "OrganizationAdmin", "RepositoryRole", "Team", "DeployKey", "EnterpriseOwner", "BusinessTeam", "EnterpriseRole", "User"}
	actors["actor_type"].ValidateDiagFunc = validation.ToDiagFunc(validation.StringInSlice(actorTypes, false))
	actors["actor_type"].Description = "The type of actor that can bypass the ruleset. Can be one of: `Integration`, `OrganizationAdmin`, `RepositoryRole`, `Team`, `DeployKey`, `EnterpriseOwner`, `BusinessTeam`, `EnterpriseRole`, or `User`."

	return &schema.Resource{
		Description:   "Manages a repository ruleset across organizations in a GitHub enterprise.",
		CreateContext: resourceGithubEnterpriseRulesetCreate,
		ReadContext:   resourceGithubEnterpriseRulesetRead,
		UpdateContext: resourceGithubEnterpriseRulesetUpdate,
		DeleteContext: resourceGithubEnterpriseRulesetDelete,
		Importer:      &schema.ResourceImporter{StateContext: schema.ImportStatePassthroughContext},
		CustomizeDiff: resourceGithubOrganizationRulesetDiff,
		Schema:        fields,
	}
}

func enterpriseRulesetOrganizationPropertySchema(repositoryProperty *schema.Schema) *schema.Schema {
	repositoryTargets := repositoryProperty.Elem.(*schema.Resource).Schema
	targets := make(map[string]*schema.Schema, len(repositoryTargets))
	for _, name := range []string{"include", "exclude"} {
		target := *repositoryTargets[name]
		fields := target.Elem.(*schema.Resource).Schema
		target.Elem = &schema.Resource{Schema: map[string]*schema.Schema{
			"name": {
				Type:        schema.TypeString,
				Required:    true,
				Description: "The name of the organization property to target.",
			},
			"property_values": fields["property_values"],
		}}
		targets[name] = &target
	}
	targets["include"].Description = "The organization properties and values to include. All of these properties must match for the condition to pass."
	targets["exclude"].Description = "The organization properties and values to exclude. The ruleset does not apply if any of these properties match."
	return &schema.Schema{
		Type:        schema.TypeList,
		Optional:    true,
		MaxItems:    1,
		Description: "Targets organizations by custom property values.",
		Elem:        &schema.Resource{Schema: targets},
	}
}

func enterpriseRulesetRequest(d *schema.ResourceData, enterprise string) github.RepositoryRuleset {
	ruleset := rulesetObject(d, enterprise, github.RulesetSourceTypeEnterprise)
	if ruleset.Conditions == nil {
		return ruleset
	}

	conditions := d.Get("conditions").([]any)[0].(map[string]any)
	if ids := conditions["organization_id"].([]any); len(ids) > 0 {
		orgIDs := make([]int64, 0, len(ids))
		for _, id := range ids {
			if id != nil {
				orgIDs = append(orgIDs, toInt64(id))
			}
		}
		ruleset.Conditions.OrganizationID = &github.RepositoryRulesetOrganizationIDsConditionParameters{OrganizationIDs: orgIDs}
	}
	if names := conditions["organization_name"].([]any); len(names) > 0 {
		name := names[0].(map[string]any)
		ruleset.Conditions.OrganizationName = &github.RepositoryRulesetOrganizationNamesConditionParameters{
			Include: expandStringList(name["include"].([]any)),
			Exclude: expandStringList(name["exclude"].([]any)),
		}
	}
	if properties := conditions["organization_property"].([]any); len(properties) > 0 {
		targets := expandRepositoryPropertyConditions(properties)
		ruleset.Conditions.OrganizationProperty = &github.RepositoryRulesetOrganizationPropertyConditionParameters{
			Include: targets.Include,
			Exclude: targets.Exclude,
		}
	}
	return ruleset
}

func flattenEnterpriseRulesetConditions(ctx context.Context, conditions *github.RepositoryRulesetConditions) []any {
	state := flattenConditions(ctx, conditions, true)
	if len(state) == 0 {
		return state
	}

	fields := state[0].(map[string]any)
	if names := conditions.OrganizationName; names != nil {
		fields["organization_name"] = []any{map[string]any{
			"include": names.Include,
			"exclude": names.Exclude,
		}}
	}
	if ids := conditions.OrganizationID; ids != nil {
		fields["organization_id"] = ids.OrganizationIDs
	}
	if properties := conditions.OrganizationProperty; properties != nil {
		include := flattenRulesetRepositoryPropertyTargetParameters(properties.Include)
		exclude := flattenRulesetRepositoryPropertyTargetParameters(properties.Exclude)
		for _, targets := range [][]map[string]any{include, exclude} {
			for _, target := range targets {
				delete(target, "source")
			}
		}
		fields["organization_property"] = []any{map[string]any{
			"include": include,
			"exclude": exclude,
		}}
	}
	return state
}

func parseEnterpriseRulesetID(compositeID string) (string, int64, error) {
	enterprise, rawID, err := parseID2(compositeID)
	if err != nil {
		return "", 0, fmt.Errorf("expected an enterprise ruleset ID in the form enterprise_slug:ruleset_id: %w", err)
	}
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id <= 0 || !enterpriseRulesetSlug.MatchString(enterprise) {
		return "", 0, fmt.Errorf("expected an enterprise slug and positive ruleset ID in %q", compositeID)
	}
	return enterprise, id, nil
}

func setEnterpriseRulesetState(ctx context.Context, d *schema.ResourceData, enterprise string, ruleset *github.RepositoryRuleset, resp *github.Response) diag.Diagnostics {
	fields := map[string]any{
		"enterprise_slug": enterprise,
		"name":            ruleset.Name,
		"target":          ruleset.GetTarget(),
		"enforcement":     string(ruleset.Enforcement),
		"bypass_actors":   flattenBypassActors(ctx, ruleset.BypassActors),
		"conditions":      flattenEnterpriseRulesetConditions(ctx, ruleset.Conditions),
		"rules":           flattenRulesWithWorkflowSHA(ctx, ruleset.Rules, true, true),
		"node_id":         ruleset.GetNodeID(),
		"ruleset_id":      ruleset.GetID(),
		"etag":            resp.Header.Get("ETag"),
	}
	for name, value := range fields {
		if err := d.Set(name, value); err != nil {
			return diag.FromErr(err)
		}
	}
	return nil
}

func resourceGithubEnterpriseRulesetCreate(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	enterprise := d.Get("enterprise_slug").(string)
	client := meta.(*Owner).v3client
	ruleset, resp, err := client.Enterprise.CreateRepositoryRuleset(ctx, enterprise, enterpriseRulesetRequest(d, enterprise))
	if err != nil {
		return diag.FromErr(err)
	}
	id, err := buildID(enterprise, strconv.FormatInt(ruleset.GetID(), 10))
	if err != nil {
		return diag.FromErr(err)
	}
	d.SetId(id)
	return setEnterpriseRulesetState(ctx, d, enterprise, ruleset, resp)
}

func resourceGithubEnterpriseRulesetRead(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	enterprise, id, err := parseEnterpriseRulesetID(d.Id())
	if err != nil {
		return diag.FromErr(err)
	}
	ctx = context.WithValue(ctx, ctxEtag, d.Get("etag").(string))
	client := meta.(*Owner).v3client
	ruleset, resp, err := client.Enterprise.GetRepositoryRuleset(ctx, enterprise, id)
	if err != nil {
		return diag.FromErr(deleteResourceOn404AndSwallow304OtherwiseReturnError(err, d, "enterprise ruleset %s", d.Id()))
	}
	return setEnterpriseRulesetState(ctx, d, enterprise, ruleset, resp)
}

func resourceGithubEnterpriseRulesetUpdate(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	enterprise, id, err := parseEnterpriseRulesetID(d.Id())
	if err != nil {
		return diag.FromErr(err)
	}
	client := meta.(*Owner).v3client
	ruleset, resp, err := client.Enterprise.UpdateRepositoryRuleset(ctx, enterprise, id, enterpriseRulesetRequest(d, enterprise))
	if err != nil {
		return diag.FromErr(err)
	}
	return setEnterpriseRulesetState(ctx, d, enterprise, ruleset, resp)
}

func resourceGithubEnterpriseRulesetDelete(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	enterprise, id, err := parseEnterpriseRulesetID(d.Id())
	if err != nil {
		return diag.FromErr(err)
	}
	client := meta.(*Owner).v3client
	_, err = client.Enterprise.DeleteRepositoryRuleset(ctx, enterprise, id)
	if err != nil {
		return diag.FromErr(deleteResourceOn404AndSwallow304OtherwiseReturnError(err, d, "enterprise ruleset %s", d.Id()))
	}
	return nil
}
