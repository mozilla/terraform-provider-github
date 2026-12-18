package github

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

type copilotSeat struct {
	Assignee *struct {
		Login string `json:"login"`
	} `json:"assignee"`
	Organization *struct {
		Login string `json:"login"`
	} `json:"organization"`
	Team *struct {
		Name         string `json:"name"`
		Slug         string `json:"slug"`
		AccessSource string `json:"access_source"`
	} `json:"assigning_team"`
	Cancellation string `json:"pending_cancellation_date"`
	Plan         string `json:"plan_type"`
}

type copilotSeatPage struct {
	Total int           `json:"total_seats"`
	Seats []copilotSeat `json:"seats"`
}

func copilotSeatLocation(d *schema.ResourceData, owner *Owner, enterprise bool) (string, string, error) {
	if enterprise {
		slug := d.Get("enterprise_slug").(string)
		return copilotEnterprisePath(slug, "copilot/billing/"), slug, nil
	}
	org, err := copilotOrganization(owner)
	return copilotOrganizationPath(org, "copilot/billing/"), org, err
}

func walkCopilotSeats(ctx context.Context, owner *Owner, base string, visit func(copilotSeatPage) bool) error {
	for page := 1; page > 0; {
		var result copilotSeatPage
		path := base + "seats?per_page=100&page=" + strconv.Itoa(page)
		resp, err := copilotRequest(ctx, owner.v3client, http.MethodGet, path, nil, &result)
		if err != nil {
			return err
		}
		if visit(result) {
			return nil
		}
		page = resp.NextPage
	}
	return nil
}

func resourceGithubCopilotSeat(enterprise, team bool) *schema.Resource {
	key, selection := "username", "selected_users"
	description := "Manages a direct Copilot seat assignment for a user."
	if team {
		key, selection = "team_name", "selected_teams"
		description = "Manages a Copilot seat assignment for a team."
		if enterprise {
			selection = "selected_enterprise_teams"
		}
	}
	fields := map[string]*schema.Schema{
		key: {
			Type: schema.TypeString, Required: true, ForceNew: true,
			DiffSuppressFunc: caseInsensitive(),
			ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
			Description:      "The GitHub " + strings.ReplaceAll(key, "_", " ") + " receiving the seat assignment.",
		},
	}
	if enterprise {
		fields["enterprise_slug"] = copilotEnterpriseSchema(true)
	}
	read := func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
		owner := meta.(*Owner)
		base, _, err := copilotSeatLocation(d, owner, enterprise)
		if err != nil {
			return diag.FromErr(err)
		}
		target := d.Get(key).(string)
		active, cancellation := false, false
		err = walkCopilotSeats(ctx, owner, base, func(page copilotSeatPage) bool {
			for _, seat := range page.Seats {
				if !seat.matches(target, enterprise, team) {
					continue
				}
				if seat.Cancellation == "" {
					active = true
					return true
				}
				cancellation = true
			}
			return false
		})
		if err != nil {
			return diag.FromErr(err)
		}
		// The API lists assigned users. An assigned empty team has no rows.
		if !active && (!team || cancellation) {
			d.SetId("")
		}
		return nil
	}
	change := func(ctx context.Context, d *schema.ResourceData, meta any, method string) diag.Diagnostics {
		owner := meta.(*Owner)
		base, scope, err := copilotSeatLocation(d, owner, enterprise)
		if err != nil {
			return diag.FromErr(err)
		}
		target := d.Get(key).(string)
		id, err := buildID(scope, target)
		if err != nil {
			return diag.FromErr(err)
		}
		payloadKey := selection
		if !team {
			payloadKey = "selected_usernames"
		}
		_, err = copilotRequest(ctx, owner.v3client, method, base+selection, map[string][]string{payloadKey: {target}}, nil)
		if method == http.MethodDelete && (err == nil || copilotNotFound(err)) {
			d.SetId("")
			return nil
		}
		if err != nil {
			return diag.FromErr(err)
		}
		// GitHub may take time to include new assignments in the seat listing.
		d.SetId(id)
		return nil
	}
	return &schema.Resource{
		Description: description, Schema: fields, ReadContext: read,
		Importer: &schema.ResourceImporter{StateContext: func(_ context.Context, d *schema.ResourceData, meta any) ([]*schema.ResourceData, error) {
			scope, target, err := parseID2(d.Id())
			if err != nil {
				return nil, err
			}
			if target == "" || scope == "" {
				return nil, fmt.Errorf("seat import requires a non-empty scope and target")
			}
			if enterprise {
				if err := d.Set("enterprise_slug", scope); err != nil {
					return nil, err
				}
			} else {
				org, err := copilotOrganization(meta.(*Owner))
				if err != nil {
					return nil, err
				}
				if !strings.EqualFold(org, scope) {
					return nil, fmt.Errorf("import scope %q must match provider organization %q", scope, org)
				}
			}
			if err := d.Set(key, target); err != nil {
				return nil, err
			}
			return []*schema.ResourceData{d}, nil
		}},
		CreateContext: func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
			return change(ctx, d, meta, http.MethodPost)
		},
		DeleteContext: func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
			return change(ctx, d, meta, http.MethodDelete)
		},
	}
}

func (seat copilotSeat) matches(name string, enterprise, team bool) bool {
	if enterprise && seat.Organization != nil {
		return false
	}
	if team {
		return seat.Team != nil && (enterprise || seat.Team.AccessSource != "enterprise") && strings.EqualFold(seat.Team.Name, name)
	}
	return seat.Team == nil && seat.Assignee != nil && strings.EqualFold(seat.Assignee.Login, name)
}

func dataSourceGithubEnterpriseCopilotSeats() *schema.Resource {
	return &schema.Resource{
		Description: "Lists Copilot seat assignments billed to an enterprise.",
		ReadContext: func(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
			owner := meta.(*Owner)
			base, slug, err := copilotSeatLocation(d, owner, true)
			if err != nil {
				return diag.FromErr(err)
			}
			rows := []map[string]any{}
			var total int
			err = walkCopilotSeats(ctx, owner, base, func(page copilotSeatPage) bool {
				total = page.Total
				for _, seat := range page.Seats {
					row := map[string]any{"plan_type": seat.Plan, "pending_cancellation_date": seat.Cancellation}
					if seat.Assignee != nil {
						row["username"] = seat.Assignee.Login
					}
					if seat.Team != nil {
						row["assigning_team"] = seat.Team.Slug
					}
					if seat.Organization != nil {
						row["organization"] = seat.Organization.Login
					}
					rows = append(rows, row)
				}
				return false
			})
			if err != nil {
				return diag.FromErr(fmt.Errorf("list Copilot seat assignments for %q: %w", slug, err))
			}
			d.SetId(slug)
			return copilotSetFields(d, map[string]any{"seats": rows, "total_seats": total})
		},
		Schema: map[string]*schema.Schema{
			"enterprise_slug": copilotEnterpriseSchema(false),
			"total_seats":     {Type: schema.TypeInt, Computed: true, Description: "Number of unique billed users."},
			"seats": {Type: schema.TypeList, Computed: true, Description: "Seat assignments. A user can have multiple assignments.", Elem: &schema.Resource{
				Schema: map[string]*schema.Schema{
					"username":                  {Type: schema.TypeString, Computed: true, Description: "GitHub username."},
					"organization":              {Type: schema.TypeString, Computed: true, Description: "Assigning organization, when present."},
					"assigning_team":            {Type: schema.TypeString, Computed: true, Description: "Assigning team slug, when present."},
					"plan_type":                 {Type: schema.TypeString, Computed: true, Description: "Copilot plan type."},
					"pending_cancellation_date": {Type: schema.TypeString, Computed: true, Description: "Pending cancellation date, when present."},
				},
			}},
		},
	}
}
