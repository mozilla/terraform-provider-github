resource "github_team_copilot_customizations" "example" {
  team_slug = "platform"
  customizations_json = jsonencode({
    pluginAssignments = { "review@company" = { state = "defaultEnabled" } }
    extraKnownMarketplaces = {
      company = { source = { source = "github", repo = "example-org/copilot-marketplace" } }
    }
  })
}
