variable "project_id" {
  description = "Google Cloud project ID"
  type        = string
}

variable "db_instance_name" {
  description = "Cloud SQL PostgreSQL instance name"
  type        = string
  default     = "onboarding-postgres"

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{0,96}[a-z0-9]$", var.db_instance_name))
    error_message = "Use 2-98 lowercase letters, digits or hyphens, starting with a letter and ending with a letter or digit."
  }
}

variable "region" {
  description = "Google Cloud deployment region"
  type        = string
  default     = "asia-southeast1"
}

variable "network_name" {
  description = "VPC network name"
  type        = string
  default     = "onboarding-vpc"
}

variable "subnet_name" {
  description = "Regional subnet name"
  type        = string
  default     = "onboarding-subnet"
}

variable "subnet_cidr" {
  description = "IPv4 CIDR range for the subnet"
  type        = string
  default     = "10.10.1.0/24"
}

variable "artifact_registry_name" {
  description = "Docker repository name"
  type        = string
  default     = "onboarding"
}

variable "enable_migration_job" {
  description = "Provision the Job only; Terraform never executes migrations."
  type        = bool
  default     = false
}

variable "enable_thirdparty" {
  type        = bool
  default     = false
  description = "Deploy Third-party after its image is pushed."
}

variable "enable_main_be" {
  type        = bool
  default     = false
  description = "Deploy Main BE only after successful migration execution."
}

variable "application_image" {
  description = "Versioned Artifact Registry application image URI (prefer a digest)."
  type        = string
  default     = ""
}

variable "thirdparty_image" {
  description = "Versioned Artifact Registry thirdparty image URI (prefer a digest)."
  type        = string
  default     = ""
}

variable "migration_image" {
  description = "Versioned Artifact Registry migration image URI (prefer a digest)."
  type        = string
  default     = ""
}

variable "database_secret_version" {
  description = "Main BE database secret version; pin a numeric version for reproducible releases."
  type        = string
  default     = "latest"
  validation {
    condition     = can(regex("^(latest|[1-9][0-9]*)$", var.database_secret_version))
    error_message = "Use latest or a positive numeric secret version."
  }
}

variable "migration_database_secret_version" {
  description = "Migration database secret version, separate from the runtime login."
  type        = string
  default     = "latest"
  validation {
    condition     = can(regex("^(latest|[1-9][0-9]*)$", var.migration_database_secret_version))
    error_message = "Use latest or a positive numeric secret version."
  }
}

variable "temporal_api_key_secret_version" {
  description = "Temporal API key secret version."
  type        = string
  default     = "latest"
  validation {
    condition     = can(regex("^(latest|[1-9][0-9]*)$", var.temporal_api_key_secret_version))
    error_message = "Use latest or a positive numeric secret version."
  }
}

variable "temporal_address" {
  description = "Temporal Cloud host:port endpoint, without a URL scheme."
  type        = string
  default     = ""
}

variable "temporal_namespace" {
  description = "Exact Temporal Cloud namespace."
  type        = string
  default     = ""
}

variable "temporal_task_queue" {
  description = "Task queue shared by Main BE and Workers connected to the same application database."
  type        = string
  default     = "bank-onboarding"
}

variable "temporal_worker_deployment_name" {
  description = "Stable Temporal Worker Deployment name, shared by all managed builds."
  type        = string
  default     = "onboarding"
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{0,39}$", var.temporal_worker_deployment_name))
    error_message = "Use 1-40 lowercase letters, digits or hyphens, starting with a letter."
  }
}

variable "worker_builds" {
  description = "Opt-in immutable build ID to image mapping. Retain old builds until their pinned executions drain."
  type        = map(object({ image = string }))
  default     = {}
  validation {
    condition     = alltrue([for build, config in var.worker_builds : can(regex("^[a-z0-9][a-z0-9-]{0,29}$", build)) && trimspace(config.image) != ""])
    error_message = "Build IDs must be 1-30 lowercase letters/digits/hyphens with an initial letter/digit; each image must be nonblank."
  }
}

variable "temporal_impersonator_service_account_emails" {
  description = "Exact account-specific service account emails supplied by Temporal Cloud's Access setup. Never guess these identities."
  type        = set(string)
  default     = []
  validation {
    condition     = alltrue([for email in var.temporal_impersonator_service_account_emails : can(regex("^[a-zA-Z0-9._-]+@[a-zA-Z0-9.-]+\\.iam\\.gserviceaccount\\.com$", email))])
    error_message = "Supply explicit Google service account emails from Temporal Cloud."
  }
}

variable "worker_task_queue_activities_per_second" {
  description = "Server-side Activity dispatch rate across all workers sharing the queue, including retries; use the same rate on all builds."
  type        = number
  default     = 10
  validation {
    condition     = var.worker_task_queue_activities_per_second > 0 && var.worker_task_queue_activities_per_second <= 100000
    error_message = "Use a positive rate no greater than 100000 Activity attempts per second."
  }
}
