resource "github_enterprise_copilot_model_policies" "example" {
  enterprise_slug      = "example-enterprise"
  default_availability = "disabled"
  models               = { "gpt-5.6-sol" = "enabled" }
}
