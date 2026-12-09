locals {
  services = merge(
    var.enable_main_be ? { application = var.application_image } : {},
    var.enable_thirdparty ? { thirdparty = var.thirdparty_image } : {},
  )
}

resource "google_cloud_run_v2_service" "onboarding" {
  for_each = local.services

  name                 = "onboarding-${each.key}"
  location             = var.region
  deletion_protection  = true
  ingress              = "INGRESS_TRAFFIC_ALL"
  invoker_iam_disabled = true
  default_uri_disabled = false

  # Service-level limits apply across revisions during rollouts.
  scaling {
    min_instance_count = each.key == "application" ? 0 : 1
    max_instance_count = each.key == "application" ? 3 : 1
  }

  template {
    service_account                  = google_service_account.runtime[each.key].email
    max_instance_request_concurrency = 20
    timeout                          = "60s"

    containers {
      image = each.value
      ports {
        name           = "h2c"
        container_port = 8080
      }
      resources {
        limits   = { cpu = "1", memory = "512Mi" }
        cpu_idle = true
      }
      env {
        name  = "LOG_FORMAT"
        value = "json"
      }
      env {
        name  = "LOG_LEVEL"
        value = "info"
      }
      dynamic "env" {
        for_each = each.key == "application" ? {
          TEMPORAL_ADDRESS    = var.temporal_address
          TEMPORAL_NAMESPACE  = var.temporal_namespace
          TEMPORAL_TASK_QUEUE = var.temporal_task_queue
        } : {}
        content {
          name  = env.key
          value = env.value
        }
      }
      dynamic "env" {
        for_each = each.key == "application" ? {
          DATABASE_URL     = { secret = "onboarding-database-url", version = var.database_secret_version }
          TEMPORAL_API_KEY = { secret = "onboarding-temporal-api-key", version = var.temporal_api_key_secret_version }
        } : {}
        content {
          name = env.key
          value_source {
            secret_key_ref {
              secret  = google_secret_manager_secret.onboarding[env.value.secret].secret_id
              version = env.value.version
            }
          }
        }
      }
      startup_probe {
        http_get {
          path = "/health"
          port = 8080
        }
        initial_delay_seconds = 10
        period_seconds        = 10
        timeout_seconds       = 2
        failure_threshold     = 12
      }
      liveness_probe {
        http_get {
          path = "/health"
          port = 8080
        }
        period_seconds    = 30
        timeout_seconds   = 2
        failure_threshold = 3
      }
    }

    dynamic "vpc_access" {
      for_each = each.key == "application" ? [true] : []
      content {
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
      condition     = each.value != ""
      error_message = "Set a versioned image for every enabled service."
    }
    precondition {
      condition     = each.key != "application" || (var.temporal_address != "" && var.temporal_namespace != "")
      error_message = "Main BE requires the Temporal Cloud endpoint and namespace."
    }
  }

  depends_on = [
    google_project_service.required["run.googleapis.com"],
    google_secret_manager_secret_iam_member.runtime,
    google_cloud_run_v2_job.migration,
    google_sql_database.onboarding,
    google_artifact_registry_repository.onboarding,
  ]
}
