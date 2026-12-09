resource "google_cloud_run_v2_job" "migration" {
  count = var.enable_migration_job ? 1 : 0

  name                = "onboarding-migration"
  location            = var.region
  deletion_protection = true

  template {
    task_count  = 1
    parallelism = 1
    template {
      service_account = google_service_account.runtime["migration"].email
      max_retries     = 0
      timeout         = "600s"

      containers {
        image = var.migration_image
        args  = ["up"]
        resources {
          limits = { cpu = "1", memory = "512Mi" }
        }
        env {
          name  = "GOOSE_DRIVER"
          value = "postgres"
        }
        env {
          name = "GOOSE_DBSTRING"
          value_source {
            secret_key_ref {
              secret  = google_secret_manager_secret.onboarding["onboarding-migration-database-url"].secret_id
              version = var.migration_database_secret_version
            }
          }
        }
      }
      vpc_access {
        egress = "PRIVATE_RANGES_ONLY"
        network_interfaces {
          network    = google_compute_network.onboarding.name
          subnetwork = google_compute_subnetwork.onboarding.name
        }
      }
    }
  }

  lifecycle {
    precondition {
      condition     = var.migration_image != ""
      error_message = "Set a versioned migration_image before enabling the migration Job."
    }
  }

  depends_on = [
    google_project_service.required["run.googleapis.com"],
    google_secret_manager_secret_iam_member.runtime,
    google_sql_database.onboarding,
    google_artifact_registry_repository.onboarding,
  ]
}
