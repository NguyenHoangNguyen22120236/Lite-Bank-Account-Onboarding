resource "google_compute_global_address" "private_services" {
  name          = "onboarding-private-services"
  purpose       = "VPC_PEERING"
  address_type  = "INTERNAL"
  address       = "10.20.0.0"
  prefix_length = 16
  network       = google_compute_network.onboarding.id
}

resource "google_service_networking_connection" "private_services" {
  network = google_compute_network.onboarding.id
  service = "servicenetworking.googleapis.com"
  reserved_peering_ranges = [
    google_compute_global_address.private_services.name
  ]

  depends_on = [
    google_project_service.required[
      "servicenetworking.googleapis.com"
    ]
  ]
}
