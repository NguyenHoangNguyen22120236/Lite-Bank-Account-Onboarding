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
  description = "Task queue shared with the separately operated Worker."
  type        = string
  default     = "bank-onboarding"
}
