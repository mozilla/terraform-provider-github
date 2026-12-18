resource "github_enterprise_copilot_cloud_agent_policy" "example" {
  enterprise_slug = "example-enterprise"
  policy_state    = "enabled_for_selected_orgs"
  organizations   = ["example-org"]
}
