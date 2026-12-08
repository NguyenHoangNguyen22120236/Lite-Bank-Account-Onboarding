resource "google_sql_database_instance" "onboarding" {
  name             = var.db_instance_name
  database_version = "POSTGRES_17"
  region           = var.region

  deletion_protection = true

  settings {
    edition           = "ENTERPRISE"
    tier              = "db-f1-micro"
    availability_type = "ZONAL"

    disk_type       = "PD_SSD"
    disk_size       = 10
    disk_autoresize = true

    deletion_protection_enabled = true

    ip_configuration {
      ipv4_enabled    = false
      private_network = google_compute_network.onboarding.id
      ssl_mode        = "ENCRYPTED_ONLY"

      allocated_ip_range = google_compute_global_address.private_services.name
    }

    backup_configuration {
      enabled = true
    }
  }

  # Ignore differences in disk size when planning updates.
  lifecycle {
    ignore_changes = [
      settings[0].disk_size
    ]
  }

  depends_on = [
    google_service_networking_connection.private_services,
    google_project_service.required["sqladmin.googleapis.com"]
  ]
}

resource "google_sql_database" "onboarding" {
  name     = "onboarding"
  instance = google_sql_database_instance.onboarding.name
}
