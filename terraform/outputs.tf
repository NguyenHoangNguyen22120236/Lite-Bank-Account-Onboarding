output "project_id" {
  value = var.project_id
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