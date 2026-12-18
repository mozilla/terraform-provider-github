resource "github_enterprise_copilot_team_model_policies" "example" {
  enterprise_slug = "example-enterprise"
  team_id         = 12345
  models          = { "gpt-5.6-sol" = "enabled" }
}
