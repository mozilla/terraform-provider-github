package github

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

type enterpriseAICreditBudget struct {
	ID                  string `json:"id"`
	Scope               string `json:"budget_scope"`
	Entity              string `json:"budget_entity_name"`
	User                string `json:"user"`
	SKU                 string `json:"budget_product_sku"`
	Amount              int    `json:"budget_amount"`
	PreventFurtherUsage bool   `json:"prevent_further_usage"`
	ExpiresAt           string `json:"expires_at"`
	Alerting            struct {
		Enabled    bool     `json:"will_alert"`
		Recipients []string `json:"alert_recipients"`
	} `json:"budget_alerting"`
}

func resourceGithubEnterpriseAICreditBudget() *schema.Resource {
	return &schema.Resource{
		Description:   "Manages an enterprise billing budget for GitHub AI credits.",
		CreateContext: createEnterpriseAICreditBudget, ReadContext: readEnterpriseAICreditBudget,
		UpdateContext: updateEnterpriseAICreditBudget, DeleteContext: deleteEnterpriseAICreditBudget,
		Importer: &schema.ResourceImporter{StateContext: schema.ImportStatePassthroughContext},
		Schema: map[string]*schema.Schema{
			"enterprise_slug": copilotEnterpriseSchema(true),
			"budget_id":       {Type: schema.TypeString, Computed: true, Description: "The GitHub budget ID."},
			"scope": {
				Type: schema.TypeString, Required: true, ForceNew: true,
				ValidateFunc: validation.StringInSlice([]string{"enterprise", "organization", "repository", "cost_center", "multi_user_customer", "multi_user_cost_center", "user"}, false),
				Description:  "The scope of the budget.",
			},
			"entity_name":           {Type: schema.TypeString, Optional: true, ForceNew: true, Description: "Organization login, owner/repository, or cost-center ID, depending on the scope."},
			"username":              {Type: schema.TypeString, Optional: true, ForceNew: true, Description: "GitHub username for a user-scoped budget."},
			"amount":                {Type: schema.TypeInt, Required: true, ValidateFunc: validation.IntAtLeast(0), Description: "Budget amount in whole dollars."},
			"prevent_further_usage": {Type: schema.TypeBool, Required: true, Description: "Whether usage stops when the budget is exceeded."},
			"alert_enabled":         {Type: schema.TypeBool, Optional: true, Description: "Whether budget alerts are enabled."},
			"alert_recipients":      {Type: schema.TypeSet, Optional: true, Elem: &schema.Schema{Type: schema.TypeString, ValidateFunc: validation.StringIsNotWhiteSpace}, Description: "GitHub usernames to receive budget alerts."},
			"expires_at":            {Type: schema.TypeString, Optional: true, ValidateFunc: validateCopilotDate, Description: "Expiration date for a user-scoped budget."},
		},
	}
}

func enterpriseAICreditBudgetPath(slug, id string) string {
	path := copilotEnterprisePath(slug, "settings/billing/budgets")
	if id != "" {
		path += "/" + url.PathEscape(id)
	}
	return path
}

func enterpriseBudgetAlerts(d *schema.ResourceData) map[string]any {
	return map[string]any{
		"will_alert":       d.Get("alert_enabled"),
		"alert_recipients": append([]any{}, d.Get("alert_recipients").(*schema.Set).List()...),
	}
}

func validateEnterpriseAICreditBudget(d *schema.ResourceData) diag.Diagnostics {
	scope := d.Get("scope").(string)
	_, hasEntity := d.GetOk("entity_name")
	switch scope {
	case "organization", "repository", "cost_center", "multi_user_cost_center":
		if !hasEntity {
			return diag.Errorf("entity_name is required for scope %q", scope)
		}
	default:
		if hasEntity {
			return diag.Errorf("entity_name is unavailable for scope %q", scope)
		}
	}
	_, hasUser := d.GetOk("username")
	_, hasExpiry := d.GetOk("expires_at")
	_, alerts := d.GetOk("alert_enabled")
	_, recipients := d.GetOk("alert_recipients")
	if scope == "user" && (!hasUser || alerts || recipients) {
		return diag.Errorf("user-scoped budgets require username and cannot use alerts")
	}
	if scope != "user" && (hasUser || hasExpiry) {
		return diag.Errorf("username and expires_at require a user-scoped budget")
	}
	return nil
}

func createEnterpriseAICreditBudget(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	if diagnostics := validateEnterpriseAICreditBudget(d); diagnostics.HasError() {
		return diagnostics
	}
	slug := d.Get("enterprise_slug").(string)
	body := map[string]any{
		"budget_scope": d.Get("scope"), "budget_entity_name": d.Get("entity_name"),
		"budget_type": "BundlePricing", "budget_product_sku": "ai_credits",
		"budget_amount": d.Get("amount"), "prevent_further_usage": d.Get("prevent_further_usage"),
		"budget_alerting": enterpriseBudgetAlerts(d),
	}
	if user, ok := d.GetOk("username"); ok {
		body["user"] = user
	}
	if expiry, ok := d.GetOk("expires_at"); ok {
		body["expires_at"] = expiry
	}
	var response struct {
		Budget enterpriseAICreditBudget `json:"budget"`
	}
	if _, err := copilotRequest(ctx, meta.(*Owner).v3client, http.MethodPost, enterpriseAICreditBudgetPath(slug, ""), body, &response); err != nil {
		return diag.FromErr(err)
	}
	if response.Budget.ID == "" {
		return diag.Errorf("GitHub created a budget without returning its ID")
	}
	id, err := buildID(slug, response.Budget.ID)
	if err != nil {
		return diag.FromErr(err)
	}
	d.SetId(id)
	return copilotSetFields(d, map[string]any{"budget_id": response.Budget.ID})
}

func readEnterpriseAICreditBudget(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	slug, id, err := parseID2(d.Id())
	if err != nil {
		return diag.FromErr(err)
	}
	var budget enterpriseAICreditBudget
	_, err = copilotRequest(ctx, meta.(*Owner).v3client, http.MethodGet, enterpriseAICreditBudgetPath(slug, id), nil, &budget)
	if copilotNotFound(err) {
		d.SetId("")
		return nil
	}
	if err != nil {
		return diag.FromErr(err)
	}
	if budget.SKU != "ai_credits" {
		return diag.Errorf("budget %q is not a GitHub AI credits bundle budget", id)
	}
	username := budget.User
	if budget.Scope == "user" {
		if username == "" {
			username = budget.Entity
		}
		if budget.ExpiresAt == "" || username == "" {
			// The budget-by-ID response can omit fields returned by the list endpoint.
			listed, err := findEnterpriseUserBudget(ctx, meta.(*Owner), slug, id)
			if err != nil {
				return diag.FromErr(err)
			}
			if listed != nil {
				budget.ExpiresAt = listed.ExpiresAt
				if listed.User != "" {
					username = listed.User
				}
			}
		}
		if username == "" {
			return diag.Errorf("user-scoped budget %q did not return a GitHub username", id)
		}
	}
	entity := budget.Entity
	switch budget.Scope {
	case "enterprise", "multi_user_customer", "user":
		entity = ""
	}
	return copilotSetFields(d, map[string]any{
		"enterprise_slug": slug, "budget_id": id, "scope": budget.Scope,
		"entity_name": entity, "username": username,
		"amount": budget.Amount, "prevent_further_usage": budget.PreventFurtherUsage,
		"alert_enabled": budget.Alerting.Enabled, "alert_recipients": budget.Alerting.Recipients,
		"expires_at": budget.ExpiresAt,
	})
}

func findEnterpriseUserBudget(ctx context.Context, owner *Owner, slug, id string) (*enterpriseAICreditBudget, error) {
	for page := 1; ; page++ {
		query := url.Values{"scope": {"user"}, "per_page": {"100"}, "page": {strconv.Itoa(page)}}
		var result struct {
			Budgets []enterpriseAICreditBudget `json:"budgets"`
			HasNext bool                       `json:"has_next_page"`
		}
		resp, err := copilotRequest(ctx, owner.v3client, http.MethodGet, enterpriseAICreditBudgetPath(slug, "")+"?"+query.Encode(), nil, &result)
		if err != nil {
			return nil, err
		}
		for _, budget := range result.Budgets {
			if budget.ID == id {
				return &budget, nil
			}
		}
		if !result.HasNext && resp.NextPage == 0 {
			return nil, nil
		}
	}
}

func updateEnterpriseAICreditBudget(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	if diagnostics := validateEnterpriseAICreditBudget(d); diagnostics.HasError() {
		return diagnostics
	}
	slug, id, err := parseID2(d.Id())
	if err != nil {
		return diag.FromErr(err)
	}
	body := map[string]any{}
	if d.HasChange("amount") {
		body["budget_amount"] = d.Get("amount")
	}
	if d.HasChange("prevent_further_usage") {
		body["prevent_further_usage"] = d.Get("prevent_further_usage")
	}
	if d.HasChanges("alert_enabled", "alert_recipients") {
		body["budget_alerting"] = enterpriseBudgetAlerts(d)
	}
	if d.HasChange("expires_at") {
		var expiry any
		if value, ok := d.GetOk("expires_at"); ok {
			expiry = value
		}
		body["expires_at"] = expiry
	}
	if len(body) != 0 {
		if _, err := copilotRequest(ctx, meta.(*Owner).v3client, http.MethodPatch, enterpriseAICreditBudgetPath(slug, id), body, nil); err != nil {
			return diag.FromErr(err)
		}
	}
	return readEnterpriseAICreditBudget(ctx, d, meta)
}

func deleteEnterpriseAICreditBudget(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	slug, id, err := parseID2(d.Id())
	if err != nil {
		return diag.FromErr(err)
	}
	_, err = copilotRequest(ctx, meta.(*Owner).v3client, http.MethodDelete, enterpriseAICreditBudgetPath(slug, id), nil, nil)
	if err != nil && !copilotNotFound(err) {
		return diag.FromErr(err)
	}
	d.SetId("")
	return nil
}
