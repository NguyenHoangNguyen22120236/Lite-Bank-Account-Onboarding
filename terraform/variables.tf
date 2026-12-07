variable "project_id" {
  description = "Google Cloud project ID"
  type        = string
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