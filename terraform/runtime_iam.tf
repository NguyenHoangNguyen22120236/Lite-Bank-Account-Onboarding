resource "google_service_account" "runtime" {
  for_each = toset(["application", "thirdparty", "migration", "worker"])

  account_id   = "onboarding-${each.key}"
  display_name = "Onboarding ${each.key} runtime"

  depends_on = [google_project_service.required["iam.googleapis.com"]]
}

locals {
  runtime_secrets = {
    application_database = { runtime = "application", secret = "onboarding-database-url" }
    application_temporal = { runtime = "application", secret = "onboarding-temporal-api-key" }
    worker_temporal      = { runtime = "worker", secret = "onboarding-temporal-api-key" }
    migration_database   = { runtime = "migration", secret = "onboarding-migration-database-url" }
  }
}

resource "google_secret_manager_secret_iam_member" "runtime" {
  for_each = local.runtime_secrets

  secret_id = google_secret_manager_secret.onboarding[each.value.secret].id
  role      = "roles/secretmanager.secretAccessor"
  member    = "serviceAccount:${google_service_account.runtime[each.value.runtime].email}"
}
