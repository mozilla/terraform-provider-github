resource "github_enterprise_ai_credit_budget" "example" {
  enterprise_slug       = "example-enterprise"
  scope                 = "enterprise"
  amount                = 500
  prevent_further_usage = false
  alert_enabled         = true
  alert_recipients      = ["octocat"]
}
