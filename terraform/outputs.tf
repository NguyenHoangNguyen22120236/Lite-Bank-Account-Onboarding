output "project_id" {
  value = var.project_id
}

output "private_services_cidr" {
  description = "Reserved Private Services Access range"
  value       = "${google_compute_global_address.private_services.address}/${google_compute_global_address.private_services.prefix_length}"
}

output "database_instance_name" {
  value = google_sql_database_instance.onboarding.name
}

output "database_connection_name" {
  description = "Cloud SQL connection name; contains no credentials"
  value       = google_sql_database_instance.onboarding.connection_name
}

output "database_private_ip" {
  value = google_sql_database_instance.onboarding.private_ip_address
}

output "database_name" {
  value = google_sql_database.onboarding.name
}

output "secret_ids" {
  description = "Secret container resource IDs; no secret versions are managed"
  value       = { for name, secret in google_secret_manager_secret.onboarding : name => secret.id }
}

output "vpc_id" {
  value = google_compute_network.onboarding.id
}

output "subnet_id" {
  value = google_compute_subnetwork.onboarding.id
}

output "subnet_cidr" {
  value = google_compute_subnetwork.onboarding.ip_cidr_range
}

output "artifact_registry_url" {
  value = "${var.region}-docker.pkg.dev/${var.project_id}/${google_artifact_registry_repository.onboarding.repository_id}"
}

output "service_urls" {
  description = "Default HTTPS Cloud Run URLs for enabled services."
  value       = { for name, service in google_cloud_run_v2_service.onboarding : name => service.uri }
}

output "migration_job_name" {
  description = "Job to execute manually and await before enabling Main BE."
  value       = one(google_cloud_run_v2_job.migration[*].name)
}

output "runtime_service_accounts" {
  value = { for name, account in google_service_account.runtime : name => account.email }
}

output "managed_worker_pools" {
  description = "Build to pool mapping for operator-run Temporal version registration; counts are owned by Temporal."
  value       = { for build, pool in google_cloud_run_v2_worker_pool.managed : build => pool.name }
}

output "worker_scaler_service_account" {
  description = "Invoker identity for Temporal compute configuration; distinct from the worker runtime account."
  value       = one(google_service_account.worker_scaler[*].email)
}

output "worker_deployment_name" {
  value = var.temporal_worker_deployment_name
}
