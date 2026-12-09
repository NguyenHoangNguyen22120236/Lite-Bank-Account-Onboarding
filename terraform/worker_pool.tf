resource "google_cloud_run_v2_worker_pool" "onboarding" {
  count = var.enable_worker ? 1 : 0

  name                = "onboarding-worker"
  location            = var.region
  deletion_protection = true

  scaling {
    scaling_mode          = "MANUAL"
    manual_instance_count = var.worker_instance_count
  }

  template {
    service_account = google_service_account.runtime["worker"].email

    containers {
      image = var.worker_image
      resources {
        limits = { cpu = "1", memory = "512Mi" }
      }
      dynamic "env" {
        for_each = {
          LOG_FORMAT              = "json"
          LOG_LEVEL               = "info"
          TEMPORAL_ADDRESS        = var.temporal_address
          TEMPORAL_NAMESPACE      = var.temporal_namespace
          TEMPORAL_TASK_QUEUE     = var.temporal_task_queue
          APPLICATION_SERVICE_URL = try(google_cloud_run_v2_service.onboarding["application"].uri, "")
          THIRD_PARTY_SERVICE_URL = try(google_cloud_run_v2_service.onboarding["thirdparty"].uri, "")
        }
        content {
          name  = env.key
          value = env.value
        }
      }
      env {
        name = "TEMPORAL_API_KEY"
        value_source {
          secret_key_ref {
            secret  = google_secret_manager_secret.onboarding["onboarding-temporal-api-key"].secret_id
            version = var.temporal_api_key_secret_version
          }
        }
      }
    }
  }

  lifecycle {
    precondition {
      condition     = trimspace(var.worker_image) != ""
      error_message = "Set a versioned worker_image before enabling the Worker Pool."
    }
    precondition {
      condition     = var.enable_main_be && var.enable_thirdparty
      error_message = "The Worker Pool requires both Main BE and Third-party services enabled."
    }
    precondition {
      condition     = can(regex("^[^/:[:space:]]+:[0-9]+$", var.temporal_address)) && trimspace(var.temporal_namespace) != "" && trimspace(var.temporal_task_queue) != ""
      error_message = "The Worker Pool requires a Temporal host:port endpoint, namespace, and nonblank task queue."
    }
  }

  depends_on = [
    google_project_service.required["run.googleapis.com"],
    google_secret_manager_secret_iam_member.runtime["worker_temporal"],
    google_artifact_registry_repository.onboarding,
  ]
}
