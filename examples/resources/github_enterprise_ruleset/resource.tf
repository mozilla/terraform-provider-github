resource "github_enterprise_ruleset" "example" {
  enterprise_slug = "example-enterprise"
  name            = "Evaluate required workflow"
  target          = "branch"
  enforcement     = "evaluate"

  conditions {
    organization_name {
      include = ["~ALL"]
      exclude = []
    }

    repository_property {
      include = [{
        name            = "requires_workflow"
        property_values = ["true"]
        source          = "custom"
      }]
    }

    ref_name {
      include = ["~DEFAULT_BRANCH"]
      exclude = []
    }
  }

  rules {
    required_workflows {
      required_workflow {
        repository_id = 123456789
        path          = ".github/workflows/verify.yml"
        ref           = "refs/heads/main"
      }
    }
  }
}
