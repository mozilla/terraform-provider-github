package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

func dataSourceGithubEnterpriseCopilotMetricsReport() *schema.Resource {
	reportTypes := []string{"enterprise-1-day", "enterprise-28-day/latest", "repos-1-day", "user-teams-1-day", "users-1-day", "users-28-day/latest"}
	return &schema.Resource{
		Description: "Gets the temporary download links for an enterprise Copilot metrics report.",
		Schema: map[string]*schema.Schema{
			"enterprise_slug":  copilotEnterpriseSchema(false),
			"report_type":      {Type: schema.TypeString, Required: true, ValidateFunc: validation.StringInSlice(reportTypes, false), Description: "The report type. Accepted values are enterprise-1-day, enterprise-28-day/latest, repos-1-day, user-teams-1-day, users-1-day, and users-28-day/latest."},
			"day":              {Type: schema.TypeString, Optional: true, ValidateFunc: validateCopilotDate, Description: "Report day (YYYY-MM-DD). Required for daily reports."},
			"download_links":   {Type: schema.TypeList, Computed: true, Sensitive: true, Elem: &schema.Schema{Type: schema.TypeString}, Description: "Temporary signed URLs for the NDJSON report."},
			"report_start_day": {Type: schema.TypeString, Computed: true, Description: "First day covered by the report."},
			"report_end_day":   {Type: schema.TypeString, Computed: true, Description: "Last day covered by the report."},
		},
		ReadContext: readEnterpriseCopilotMetricsReport,
	}
}

func readEnterpriseCopilotMetricsReport(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	slug := d.Get("enterprise_slug").(string)
	report := d.Get("report_type").(string)
	day := d.Get("day").(string)
	latest := report == "enterprise-28-day/latest" || report == "users-28-day/latest"
	path := copilotEnterprisePath(slug, "copilot/metrics/reports/"+report)
	if latest && day != "" {
		return diag.Errorf("day is only supported for daily reports")
	}
	if !latest {
		if day == "" {
			return diag.Errorf("day is required for a daily report")
		}
		path += "?" + url.Values{"day": {day}}.Encode()
	}
	var result struct {
		Links []string `json:"download_links"`
		Day   string   `json:"report_day"`
		Start string   `json:"report_start_day"`
		End   string   `json:"report_end_day"`
	}
	if _, err := copilotRequest(ctx, meta.(*Owner).v3client, http.MethodGet, path, nil, &result); err != nil {
		return diag.FromErr(err)
	}
	if !latest {
		result.Start, result.End = result.Day, result.Day
	}
	d.SetId(slug + ":" + report + ":" + result.Start)
	return copilotSetFields(d, map[string]any{
		"download_links": result.Links, "report_start_day": result.Start, "report_end_day": result.End,
	})
}

func dataSourceGithubEnterpriseAICreditUsage() *schema.Resource {
	return &schema.Resource{
		Description: "Gets enterprise AI credit consumption and spending from GitHub billing.",
		Schema: map[string]*schema.Schema{
			"enterprise_slug": copilotEnterpriseSchema(false),
			"year":            {Type: schema.TypeInt, Optional: true, ValidateFunc: validation.IntBetween(1000, 9999), Description: "Year to report on."},
			"month":           {Type: schema.TypeInt, Optional: true, ValidateFunc: validation.IntBetween(1, 12), Description: "Month to report on."},
			"day":             {Type: schema.TypeInt, Optional: true, ValidateFunc: validation.IntBetween(1, 31), Description: "Day to report on."},
			"organization":    {Type: schema.TypeString, Optional: true, Description: "Filter by organization login."},
			"user":            {Type: schema.TypeString, Optional: true, Description: "Filter by username."},
			"model":           {Type: schema.TypeString, Optional: true, Description: "Filter by model."},
			"product":         {Type: schema.TypeString, Optional: true, Description: "Filter by product."},
			"cost_center_id":  {Type: schema.TypeString, Optional: true, Description: "Filter by cost-center ID. Use none for unallocated usage."},
			"report_json":     {Type: schema.TypeString, Computed: true, Sensitive: true, Description: "The billing report as JSON, including quantities, amounts, and token totals by SKU and model."},
		},
		ReadContext: readEnterpriseAICreditUsage,
	}
}

func readEnterpriseAICreditUsage(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	slug := d.Get("enterprise_slug").(string)
	params := url.Values{}
	for _, key := range []string{"year", "month", "day"} {
		if value, ok := d.GetOk(key); ok {
			params.Set(key, strconv.Itoa(value.(int)))
		}
	}
	for _, key := range []string{"organization", "user", "model", "product", "cost_center_id"} {
		if value, ok := d.GetOk(key); ok {
			params.Set(key, value.(string))
		}
	}
	path := copilotEnterprisePath(slug, "settings/billing/ai_credit/usage")
	if len(params) != 0 {
		path += "?" + params.Encode()
	}
	var report json.RawMessage
	if _, err := copilotRequest(ctx, meta.(*Owner).v3client, http.MethodGet, path, nil, &report); err != nil {
		return diag.FromErr(err)
	}
	d.SetId(path)
	return copilotSetFields(d, map[string]any{"report_json": string(report)})
}
