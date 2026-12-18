package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	gh "github.com/google/go-github/v92/github"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

const copilotAPIVersion = "2026-03-10"

func copilotEnterprisePath(enterprise, suffix string) string {
	return "enterprises/" + url.PathEscape(enterprise) + "/" + suffix
}

func copilotOrganizationPath(owner, suffix string) string {
	return "orgs/" + url.PathEscape(owner) + "/" + suffix
}

func copilotRequest(ctx context.Context, client *gh.Client, method, path string, body, result any) (*gh.Response, error) {
	req, err := client.NewRequest(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-GitHub-Api-Version", copilotAPIVersion)
	resp, err := client.Do(req, result)
	if err != nil {
		return resp, fmt.Errorf("%s %s: %w", method, path, err)
	}
	return resp, nil
}

func copilotEnterpriseSchema(forceNew bool) *schema.Schema {
	return &schema.Schema{
		Type: schema.TypeString, Required: true, ForceNew: forceNew,
		ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
		Description:      "The slug of the enterprise.",
	}
}

func copilotSetFields(d *schema.ResourceData, fields map[string]any) diag.Diagnostics {
	for key, value := range fields {
		if err := d.Set(key, value); err != nil {
			return diag.FromErr(err)
		}
	}
	return nil
}

// Singleton policies have no documented delete operation or universal reset value.
func forgetCopilotPolicy(_ context.Context, d *schema.ResourceData, _ any) diag.Diagnostics {
	d.SetId("")
	return nil
}

func copilotOrganization(owner *Owner) (string, error) {
	return owner.name, checkOrganization(owner)
}

func copilotNotFound(err error) bool {
	var response *gh.ErrorResponse
	return errors.As(err, &response) && response.Response != nil && response.Response.StatusCode == http.StatusNotFound
}

func validateCopilotDate(value any, key string) ([]string, []error) {
	if _, err := time.Parse("2006-01-02", value.(string)); err != nil {
		return nil, []error{fmt.Errorf("%s must be a date in YYYY-MM-DD format: %w", key, err)}
	}
	return nil, nil
}
