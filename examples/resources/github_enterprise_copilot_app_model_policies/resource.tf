resource "github_enterprise_copilot_app_model_policies" "example" {
  enterprise_slug = "example-enterprise"
  models          = { "gpt-5.6-sol" = "enabled" }
}
