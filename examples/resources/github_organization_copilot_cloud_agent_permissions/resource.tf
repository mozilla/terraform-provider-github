resource "github_organization_copilot_cloud_agent_permissions" "example" {
  enabled_repositories = "selected"
  repository_ids       = [12345, 67890]
}
