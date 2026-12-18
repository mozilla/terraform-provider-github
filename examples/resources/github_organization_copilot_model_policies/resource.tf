resource "github_organization_copilot_model_policies" "example" {
  default_availability = "disabled"
  models               = { "gpt-5.6-sol" = "enabled" }
}
