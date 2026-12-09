locals {
  secret_names = toset([
    "onboarding-database-url",
    "onboarding-temporal-api-key",
    "onboarding-migration-database-url"
  ])
}

resource "google_secret_manager_secret" "onboarding" {
  for_each = local.secret_names

  secret_id = each.value

  replication {
    auto {}
  }

  depends_on = [
    google_project_service.required[
      "secretmanager.googleapis.com"
    ]
  ]
}
