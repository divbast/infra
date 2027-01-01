# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

resource "github_repository_ruleset" "default_branch" {
  name        = "default-branch"
  repository  = github_repository.this.name
  target      = "branch"
  enforcement = "active"

  conditions {
    ref_name {
      include = ["~DEFAULT_BRANCH"]
      exclude = []
    }
  }

  # Org admins may merge a PR whose checks are stuck, but nobody pushes to
  # the default branch directly. actor_id stays unset for OrganizationAdmin.
  bypass_actors {
    actor_type  = "OrganizationAdmin"
    bypass_mode = "pull_request"
  }

  rules {
    deletion            = true
    non_fast_forward    = true
    required_signatures = true

    pull_request {
      # Raised when a second maintainer joins; one person cannot review
      # their own PRs.
      required_approving_review_count = 0
      allowed_merge_methods           = ["merge", "squash"]
    }

    dynamic "merge_queue" {
      for_each = var.settings.merge_queue ? [1] : []

      content {
        merge_method                      = "SQUASH"
        grouping_strategy                 = "ALLGREEN"
        max_entries_to_build              = 1
        min_entries_to_merge              = 1
        max_entries_to_merge              = 5
        min_entries_to_merge_wait_minutes = 0
        check_response_timeout_minutes    = 360
      }
    }

    dynamic "required_status_checks" {
      for_each = length(var.settings.required_checks) > 0 ? [1] : []

      content {
        # The merge queue tests each PR on top of main, which is what
        # "up to date" gave, so with the queue on the rule is dropped.
        strict_required_status_checks_policy = !var.settings.merge_queue

        dynamic "required_check" {
          for_each = var.settings.required_checks

          content {
            context = required_check.value
            # The GitHub Actions app: no other integration can satisfy the
            # check, and the ruleset does not drift on a null source.
            integration_id = 15368
          }
        }
      }
    }
  }

  lifecycle {
    destroy = false
  }
}

# Bypass is per ruleset, not per rule, so tags take two rulesets: an App
# can then be let create tags without being let move or delete them.
resource "github_repository_ruleset" "tag_creation" {
  name        = "tag-creation"
  repository  = github_repository.this.name
  target      = "tag"
  enforcement = "active"

  conditions {
    ref_name {
      include = ["~ALL"]
      exclude = []
    }
  }

  bypass_actors {
    actor_type  = "OrganizationAdmin"
    bypass_mode = "always"
  }

  # An Integration's actor_id is the App ID (GET /apps/<slug>), not an
  # installation ID.
  dynamic "bypass_actors" {
    for_each = var.settings.tag_creator_app_ids

    content {
      actor_type  = "Integration"
      actor_id    = bypass_actors.value
      bypass_mode = "always"
    }
  }

  rules {
    creation = true
  }

  lifecycle {
    destroy = false
  }
}

# A tag, once it exists, is moved or deleted by an org admin or not at all.
# Never give this ruleset another bypass actor.
resource "github_repository_ruleset" "tag_update_deletion" {
  name        = "tag-update-deletion"
  repository  = github_repository.this.name
  target      = "tag"
  enforcement = "active"

  conditions {
    ref_name {
      include = ["~ALL"]
      exclude = []
    }
  }

  bypass_actors {
    actor_type  = "OrganizationAdmin"
    bypass_mode = "always"
  }

  rules {
    update   = true
    deletion = true
  }

  # Updated only after tag_creation, so a rule moving from here into
  # tag_creation stays enforced mid-apply. A move the other way updates
  # tag_creation first: that apply needs this edge reversed.
  depends_on = [github_repository_ruleset.tag_creation]

  lifecycle {
    destroy = false
  }
}
