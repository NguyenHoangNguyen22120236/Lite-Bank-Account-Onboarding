# Each immutable build has its own pool. MANUAL means the external Temporal
# controller sets the count through the Cloud Run API, not request autoscaling.
resource "google_cloud_run_v2_worker_pool" "managed" {
  for_each = var.worker_builds

  name                = "onboarding-worker-${each.key}"
  location            = var.region
  deletion_protection = true

  scaling {
    scaling_mode          = "MANUAL"
    manual_instance_count = 0
  }

  template {
    service_account = google_service_account.runtime["worker"].email
    containers {
      image = each.value.image
      resources {
        limits = { cpu = "1", memory = "512Mi" }
      }
      dynamic "env" {
        for_each = {
          LOG_FORMAT                                = "json"
          LOG_LEVEL                                 = "info"
          TEMPORAL_ADDRESS                          = var.temporal_address
          TEMPORAL_NAMESPACE                        = var.temporal_namespace
          TEMPORAL_TASK_QUEUE                       = var.temporal_task_queue
          TEMPORAL_WORKER_USE_VERSIONING            = "true"
          TEMPORAL_WORKER_DEPLOYMENT_NAME           = var.temporal_worker_deployment_name
          TEMPORAL_WORKER_BUILD_ID                  = each.key
          TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND = tostring(var.worker_task_queue_activities_per_second)
          APPLICATION_SERVICE_URL                   = try(google_cloud_run_v2_service.onboarding["application"].uri, "")
          THIRD_PARTY_SERVICE_URL                   = try(google_cloud_run_v2_service.onboarding["thirdparty"].uri, "")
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
    ignore_changes = [scaling[0].manual_instance_count]
    precondition {
      condition     = var.enable_main_be && var.enable_thirdparty
      error_message = "Managed workers require Main BE and Third-party services."
    }
    precondition {
      condition     = length(var.temporal_impersonator_service_account_emails) > 0
      error_message = "Copy Temporal Cloud's account-specific impersonator identities before enabling managed pools."
    }
    precondition {
      condition     = can(regex("^[^/:[:space:]]+:[0-9]+$", var.temporal_address)) && trimspace(var.temporal_namespace) != "" && trimspace(var.temporal_task_queue) != ""
      error_message = "Managed workers require a Temporal host:port, namespace and task queue. Verify GCP namespace eligibility separately."
    }
  }

  depends_on = [
    google_project_service.required["run.googleapis.com"],
    google_secret_manager_secret_iam_member.runtime["worker_temporal"],
    google_artifact_registry_repository.onboarding,
  ]
}

# Separate scaling and runtime identities. No secrets/database grants for scaler.
resource "google_service_account" "worker_scaler" {
  count        = length(var.worker_builds) > 0 ? 1 : 0
  account_id   = "onboarding-worker-scaler"
  display_name = "Temporal onboarding Worker Pool scaler"
  depends_on   = [google_project_service.required["iam.googleapis.com"]]
}

resource "google_project_iam_custom_role" "worker_scaler" {
  count       = length(var.worker_builds) > 0 ? 1 : 0
  role_id     = "onboardingWorkerScaler"
  title       = "Onboarding Worker Pool scaler"
  permissions = ["run.workerpools.get", "run.workerpools.update"]
}

resource "google_cloud_run_v2_worker_pool_iam_member" "worker_scaler" {
  for_each = google_cloud_run_v2_worker_pool.managed
  project  = var.project_id
  location = var.region
  name     = each.value.name
  role     = google_project_iam_custom_role.worker_scaler[0].name
  member   = "serviceAccount:${google_service_account.worker_scaler[0].email}"
}

resource "google_service_account_iam_member" "temporal_impersonator" {
  for_each           = length(var.worker_builds) > 0 ? var.temporal_impersonator_service_account_emails : toset([])
  service_account_id = google_service_account.worker_scaler[0].name
  role               = "roles/iam.serviceAccountTokenCreator"
  member             = "serviceAccount:${each.value}"
}

resource "google_service_account_iam_member" "scaler_act_as_worker" {
  count              = length(var.worker_builds) > 0 ? 1 : 0
  service_account_id = google_service_account.runtime["worker"].name
  role               = "roles/iam.serviceAccountUser"
  member             = "serviceAccount:${google_service_account.worker_scaler[0].email}"
}
