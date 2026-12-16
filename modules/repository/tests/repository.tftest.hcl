# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

mock_provider "github" {}

variables {
  name                     = "example"
  settings                 = { description = "Example" }
  maintainers_team_id      = "42"
  renovate_app_client_id   = "Iv1.test"
  renovate_app_private_key = "test-key"
}

run "defaults_are_the_baseline" {
  command = plan

  assert {
    condition     = github_repository.this.visibility == "public"
    error_message = "Every divbast repo is public: private repos would be billed."
  }
  assert {
    # The provider has no default for these, and an adopted repo loses
    # whichever one is left out.
    condition = alltrue([
      github_repository.this.has_issues == true,
      github_repository.this.has_wiki == false,
      github_repository.this.has_projects == false,
      github_repository.this.has_discussions == false,
    ])
    error_message = "Issues on; wiki, projects and discussions off, each set explicitly."
  }
  assert {
    condition = alltrue([
      github_repository.this.allow_merge_commit == true,
      github_repository.this.allow_squash_merge == true,
      github_repository.this.allow_rebase_merge == false,
      github_repository.this.allow_auto_merge == false,
    ])
    error_message = "Merge commits and squash only: GitHub cannot sign a rebase."
  }
  assert {
    condition = alltrue([
      github_repository.this.squash_merge_commit_title == "COMMIT_OR_PR_TITLE",
      github_repository.this.squash_merge_commit_message == "COMMIT_MESSAGES",
    ])
    error_message = "A one-commit squash must keep that commit's subject, body and trailers."
  }
  assert {
    condition = alltrue([
      github_repository.this.delete_branch_on_merge == true,
      github_repository.this.allow_update_branch == true,
      github_repository.this.archive_on_destroy == true,
    ])
    error_message = "Branches go on merge, PRs can be updated, and a destroy archives."
  }
  assert {
    condition = alltrue([
      github_repository.this.security_and_analysis[0].secret_scanning[0].status == "enabled",
      github_repository.this.security_and_analysis[0].secret_scanning_push_protection[0].status == "enabled",
    ])
    error_message = "Secret scanning and push protection on."
  }
  assert {
    condition     = github_repository_vulnerability_alerts.this.enabled == true
    error_message = "Dependabot alerts on."
  }
  assert {
    condition     = github_repository_dependabot_security_updates.this.enabled == false
    error_message = "Renovate does the updates, not Dependabot."
  }
  assert {
    condition     = github_team_repository.maintainers.permission == "maintain"
    error_message = "The maintainers team maintains the repo."
  }
}

run "default_branch_ruleset" {
  command = plan

  assert {
    condition = alltrue([
      github_repository_ruleset.default_branch.target == "branch",
      github_repository_ruleset.default_branch.enforcement == "active",
      github_repository_ruleset.default_branch.conditions[0].ref_name[0].include == tolist(["~DEFAULT_BRANCH"]),
    ])
    error_message = "An active ruleset on the default branch."
  }
  assert {
    condition = alltrue([
      github_repository_ruleset.default_branch.rules[0].deletion == true,
      github_repository_ruleset.default_branch.rules[0].non_fast_forward == true,
      github_repository_ruleset.default_branch.rules[0].required_signatures == true,
    ])
    error_message = "No deletion, no force push, signed commits only."
  }
  assert {
    condition = alltrue([
      github_repository_ruleset.default_branch.rules[0].pull_request[0].required_approving_review_count == 0,
      toset(github_repository_ruleset.default_branch.rules[0].pull_request[0].allowed_merge_methods) == toset(["merge", "squash"]),
    ])
    error_message = "A PR is required, with no approvals while there is one maintainer, merged by merge commit or squash."
  }
  assert {
    condition = alltrue([
      length(github_repository_ruleset.default_branch.bypass_actors) == 1,
      github_repository_ruleset.default_branch.bypass_actors[0].actor_type == "OrganizationAdmin",
      github_repository_ruleset.default_branch.bypass_actors[0].bypass_mode == "pull_request",
    ])
    error_message = "Only org admins bypass, and only by merging a PR."
  }
}

run "required_checks_come_from_actions" {
  command = plan

  variables {
    settings = { description = "x", required_checks = ["required", "plan"] }
  }

  assert {
    condition     = github_repository_ruleset.default_branch.rules[0].required_status_checks[0].strict_required_status_checks_policy == true
    error_message = "A branch must be up to date with main before it merges."
  }
  assert {
    condition     = toset([for c in github_repository_ruleset.default_branch.rules[0].required_status_checks[0].required_check : c.context]) == toset(["required", "plan"])
    error_message = "Exactly the named checks are required."
  }
  assert {
    condition     = alltrue([for c in github_repository_ruleset.default_branch.rules[0].required_status_checks[0].required_check : c.integration_id == 15368])
    error_message = "Each check must come from GitHub Actions, so nothing else can satisfy it."
  }
  assert {
    condition     = length(github_repository_ruleset.default_branch.rules[0].merge_queue) == 0
    error_message = "Without merge_queue, the ruleset has no merge queue rule."
  }
}

run "merge_queue_replaces_up_to_date" {
  command = plan

  variables {
    settings = { description = "x", required_checks = ["required"], merge_queue = true }
  }

  assert {
    condition = alltrue([
      github_repository_ruleset.default_branch.rules[0].merge_queue[0].merge_method == "SQUASH",
      github_repository_ruleset.default_branch.rules[0].merge_queue[0].grouping_strategy == "ALLGREEN",
      github_repository_ruleset.default_branch.rules[0].merge_queue[0].max_entries_to_build == 1,
      github_repository_ruleset.default_branch.rules[0].merge_queue[0].min_entries_to_merge == 1,
      github_repository_ruleset.default_branch.rules[0].merge_queue[0].max_entries_to_merge == 5,
      github_repository_ruleset.default_branch.rules[0].merge_queue[0].min_entries_to_merge_wait_minutes == 0,
      github_repository_ruleset.default_branch.rules[0].merge_queue[0].check_response_timeout_minutes == 360,
    ])
    error_message = "The queue squashes, builds one entry at a time and waits up to 360 minutes for checks."
  }
  assert {
    condition     = github_repository_ruleset.default_branch.rules[0].required_status_checks[0].strict_required_status_checks_policy == false
    error_message = "The queue tests each PR on top of main, so the up-to-date rule is dropped."
  }
}

run "no_checks_no_status_rule" {
  command = plan

  variables {
    settings = { description = "x", required_checks = [] }
  }

  assert {
    condition     = length(github_repository_ruleset.default_branch.rules[0].required_status_checks) == 0
    error_message = "A repo without CI has no status-check rule."
  }
}

run "tag_creation_is_admin_only" {
  command = plan

  assert {
    condition = alltrue([
      github_repository_ruleset.tag_creation.target == "tag",
      github_repository_ruleset.tag_creation.enforcement == "active",
      github_repository_ruleset.tag_creation.conditions[0].ref_name[0].include == tolist(["~ALL"]),
      github_repository_ruleset.tag_creation.rules[0].creation == true,
    ])
    error_message = "Every tag is created by bypass only."
  }
  assert {
    # A bypass here must never reach moving or deleting a tag.
    condition = alltrue([
      github_repository_ruleset.tag_creation.rules[0].update != true,
      github_repository_ruleset.tag_creation.rules[0].deletion != true,
    ])
    error_message = "The creation ruleset blocks creation and nothing else."
  }
  assert {
    condition = alltrue([
      length(github_repository_ruleset.tag_creation.bypass_actors) == 1,
      github_repository_ruleset.tag_creation.bypass_actors[0].actor_type == "OrganizationAdmin",
      github_repository_ruleset.tag_creation.bypass_actors[0].bypass_mode == "always",
    ])
    error_message = "With no tag creator named, only org admins create tags."
  }
}

run "tag_update_deletion_is_admin_only" {
  command = plan

  assert {
    condition = alltrue([
      github_repository_ruleset.tag_update_deletion.target == "tag",
      github_repository_ruleset.tag_update_deletion.enforcement == "active",
      github_repository_ruleset.tag_update_deletion.conditions[0].ref_name[0].include == tolist(["~ALL"]),
      github_repository_ruleset.tag_update_deletion.rules[0].update == true,
      github_repository_ruleset.tag_update_deletion.rules[0].deletion == true,
      github_repository_ruleset.tag_update_deletion.rules[0].creation != true,
    ])
    error_message = "Every tag is moved and deleted by bypass only; creation is the other ruleset's."
  }
  assert {
    condition = alltrue([
      length(github_repository_ruleset.tag_update_deletion.bypass_actors) == 1,
      github_repository_ruleset.tag_update_deletion.bypass_actors[0].actor_type == "OrganizationAdmin",
      github_repository_ruleset.tag_update_deletion.bypass_actors[0].bypass_mode == "always",
    ])
    error_message = "Only org admins move or delete tags."
  }
}

run "tag_creators_only_create" {
  command = plan

  variables {
    settings = { description = "x", tag_creator_app_ids = [5691200] }
  }

  assert {
    condition = alltrue([
      length(github_repository_ruleset.tag_creation.bypass_actors) == 2,
      anytrue([for a in github_repository_ruleset.tag_creation.bypass_actors : a.actor_type == "OrganizationAdmin" && a.bypass_mode == "always"]),
      anytrue([for a in github_repository_ruleset.tag_creation.bypass_actors : a.actor_type == "Integration" && a.actor_id == 5691200 && a.bypass_mode == "always"]),
    ])
    error_message = "A named App creates tags alongside org admins, named by its App ID."
  }
  assert {
    condition = alltrue([
      length(github_repository_ruleset.tag_update_deletion.bypass_actors) == 1,
      github_repository_ruleset.tag_update_deletion.bypass_actors[0].actor_type == "OrganizationAdmin",
    ])
    error_message = "A tag creator never moves or deletes a tag."
  }
}

run "renovate_environment_is_main_only" {
  command = plan

  variables {
    settings = { description = "x", renovate = { automerge_variable = "BAIKAL_AUTOMERGE" } }
  }

  assert {
    condition     = github_repository_environment.renovate.environment == "renovate"
    error_message = "Renovate's key lives in an environment called renovate."
  }
  assert {
    condition     = github_repository_environment_deployment_policy.renovate.branch_pattern == "main"
    error_message = "Only main may deploy to the renovate environment."
  }
  assert {
    condition = alltrue([
      github_actions_environment_variable.renovate_client_id.variable_name == "RENOVATE_APP_CLIENT_ID",
      github_actions_environment_variable.renovate_client_id.value == "Iv1.test",
      github_actions_environment_secret.renovate_private_key.secret_name == "RENOVATE_APP_PRIVATE_KEY",
    ])
    error_message = "The App's client ID and key land under the names renovate.yml reads."
  }
  assert {
    condition = alltrue([
      github_actions_variable.automerge.variable_name == "BAIKAL_AUTOMERGE",
      github_actions_variable.automerge.value == "enabled",
    ])
    error_message = "The kill switch is created enabled."
  }
}

run "no_renovate_no_environment" {
  command = plan

  assert {
    condition = alltrue([
      github_repository_environment.renovate == null,
      github_repository_environment_deployment_policy.renovate == null,
      github_actions_environment_variable.renovate_client_id == null,
      github_actions_environment_secret.renovate_private_key == null,
      github_actions_variable.automerge == null,
    ])
    error_message = "A repo without Renovate gets none of its resources."
  }
}

run "extra_environments" {
  command = plan

  variables {
    settings = { description = "x", environments = { apply = { main_only = true }, plan = { main_only = false } } }
  }

  assert {
    condition     = toset(keys(github_repository_environment.extra)) == toset(["apply", "plan"])
    error_message = "Both environments are planned."
  }
  assert {
    condition = alltrue([
      keys(github_repository_environment_deployment_policy.extra) == ["apply"],
      github_repository_environment_deployment_policy.extra["apply"].branch_pattern == "main",
    ])
    error_message = "Only a main-only environment gets a deployment policy, for main."
  }
}

run "no_template_by_default" {
  command = plan

  assert {
    condition     = github_repository.this.is_template == false
    error_message = "A repo is not a template unless it says so."
  }
  assert {
    condition     = length(github_repository.this.template) == 0
    error_message = "A repo with no template setting renders no template block."
  }
}

run "is_template_is_passed_on" {
  command = plan

  variables {
    settings = { description = "x", is_template = true }
  }

  assert {
    condition     = github_repository.this.is_template == true
    error_message = "is_template reaches the repository."
  }
}

run "template_renders_one_block" {
  command = plan

  variables {
    settings = { description = "x", template = { owner = "divbast", repository = "oci-image-template" } }
  }

  assert {
    condition     = length(github_repository.this.template) == 1
    error_message = "Exactly one template block."
  }
  assert {
    condition = alltrue([
      github_repository.this.template[0].owner == "divbast",
      github_repository.this.template[0].repository == "oci-image-template",
      github_repository.this.template[0].include_all_branches == false,
    ])
    error_message = "The block names the template and copies only its default branch."
  }
}

run "rejects_a_bad_name" {
  command = plan

  variables {
    name = "bad name"
  }

  expect_failures = [var.name]
}

run "dhi_writes_token_and_username" {
  command = plan

  variables {
    settings     = { description = "x", dhi = true }
    dhi_token    = "test-dhi-token"
    dhi_username = "test-dhi-user"
  }

  assert {
    condition = alltrue([
      github_actions_secret.dhi_token.repository == "example",
      github_actions_secret.dhi_token.secret_name == "DHI_TOKEN",
      github_actions_secret.dhi_token.value == "test-dhi-token",
    ])
    error_message = "A dhi repo gets the repo secret DHI_TOKEN, holding the token."
  }
  assert {
    condition = alltrue([
      github_actions_variable.dhi_username.repository == "example",
      github_actions_variable.dhi_username.variable_name == "DHI_USERNAME",
      github_actions_variable.dhi_username.value == "test-dhi-user",
    ])
    error_message = "A dhi repo gets the repo variable DHI_USERNAME, holding the username."
  }
}

run "no_dhi_no_secret" {
  command = plan

  # Even with both given: an entry that does not build on DHI gets neither.
  variables {
    dhi_token    = "test-dhi-token"
    dhi_username = "test-dhi-user"
  }

  assert {
    condition = alltrue([
      github_actions_secret.dhi_token == null,
      github_actions_variable.dhi_username == null,
    ])
    error_message = "Without dhi = true, neither the secret nor the variable exists."
  }
}

run "no_dhi_needs_no_token" {
  command = plan

  # The empty defaults must not trip the preconditions of a disabled
  # resource: every repo but the DHI ones has no token to give.
  assert {
    condition     = github_actions_secret.dhi_token == null
    error_message = "A repo without dhi = true plans with no token given."
  }
}

run "dhi_without_token_fails" {
  command = plan

  variables {
    settings     = { description = "x", dhi = true }
    dhi_token    = ""
    dhi_username = "test-dhi-user"
  }

  # Each resource carries the check, so each reports it.
  expect_failures = [github_actions_secret.dhi_token, github_actions_variable.dhi_username]
}

run "dhi_without_username_fails" {
  command = plan

  variables {
    settings     = { description = "x", dhi = true }
    dhi_token    = "test-dhi-token"
    dhi_username = ""
  }

  expect_failures = [github_actions_secret.dhi_token, github_actions_variable.dhi_username]
}
