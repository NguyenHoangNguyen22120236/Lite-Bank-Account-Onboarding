resource "google_compute_network" "onboarding" {
  name                    = var.network_name
  auto_create_subnetworks = false
  routing_mode            = "REGIONAL"
  depends_on = [
    google_project_service.required["compute.googleapis.com"]
  ]
}

resource "google_compute_subnetwork" "onboarding" {
  name                     = var.subnet_name
  region                   = var.region
  network                  = google_compute_network.onboarding.id
  ip_cidr_range            = var.subnet_cidr
  private_ip_google_access = true
}
