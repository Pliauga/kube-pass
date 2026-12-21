variable "aws_region" {
  description = "AWS region for the optional EKS overlay."
  type        = string
  default     = "eu-west-1"
}

variable "cluster_name" {
  description = "Name of the EKS cluster and prefix for supporting resources."
  type        = string
  default     = "kube-paas"
}

variable "kubernetes_version" {
  description = "EKS control-plane Kubernetes minor version."
  type        = string
  default     = "1.31"
}

variable "project" {
  description = "Project tag applied to all resources."
  type        = string
  default     = "kube-paas"
}

variable "owner" {
  description = "Owner tag applied to all resources (for example, team or GitHub handle)."
  type        = string
  default     = "platform"
}

variable "environment" {
  description = "Environment identifier (for example, dev or prod)."
  type        = string
  default     = "dev"
}

variable "extra_tags" {
  description = "Additional tags merged onto all AWS resources."
  type        = map(string)
  default     = {}
}

variable "vpc_cidr" {
  description = "CIDR block for the dedicated VPC."
  type        = string
  default     = "10.20.0.0/16"
}

variable "az_count" {
  description = "Number of Availability Zones for private/public subnets."
  type        = number
  default     = 2

  validation {
    condition     = var.az_count >= 2 && var.az_count <= 3
    error_message = "az_count must be 2 or 3 for EKS high availability."
  }
}

variable "single_nat_gateway" {
  description = "Use one NAT gateway to reduce cost in non-production environments; set false for multi-AZ HA."
  type        = bool
  default     = true
}

variable "cluster_endpoint_public_access" {
  description = "Expose the Kubernetes API publicly. Keep false unless restricted via cluster_endpoint_public_access_cidrs."
  type        = bool
  default     = false
}

variable "cluster_endpoint_public_access_cidrs" {
  description = "Explicit CIDR allowlist for the public EKS API endpoint. Empty by default; avoid 0.0.0.0/0."
  type        = list(string)
  default     = []

  validation {
    condition     = alltrue([for cidr in var.cluster_endpoint_public_access_cidrs : cidr != "0.0.0.0/0" && cidr != "::/0"])
    error_message = "cluster_endpoint_public_access_cidrs must not allow 0.0.0.0/0 or ::/0."
  }
}

variable "enable_cluster_creator_admin_permissions" {
  description = "Grant EKS cluster-admin access entry to the Terraform caller identity. Keep false and configure explicit EKS Access Entries in shared environments."
  type        = bool
  default     = false
}

variable "node_instance_types" {
  description = "EC2 instance types for the managed worker node group."
  type        = list(string)
  default     = ["m6i.large"]
}

variable "node_capacity_type" {
  description = "Worker node capacity type (ON_DEMAND or SPOT)."
  type        = string
  default     = "ON_DEMAND"

  validation {
    condition     = contains(["ON_DEMAND", "SPOT"], var.node_capacity_type)
    error_message = "node_capacity_type must be ON_DEMAND or SPOT."
  }
}

variable "node_min_size" {
  description = "Minimum worker node count."
  type        = number
  default     = 2
}

variable "node_max_size" {
  description = "Maximum worker node count."
  type        = number
  default     = 4
}

variable "node_desired_size" {
  description = "Initial desired worker node count."
  type        = number
  default     = 2
}

variable "node_disk_size_gb" {
  description = "Root gp3 EBS volume size (GiB) per worker node."
  type        = number
  default     = 30
}

variable "ebs_kms_key_id" {
  description = "Optional KMS key ARN for worker EBS encryption. Null uses the account default aws/ebs KMS key."
  type        = string
  default     = null
}

variable "tempo_namespace" {
  description = "Kubernetes namespace running Grafana Tempo."
  type        = string
  default     = "observability"
}

variable "tempo_service_account_name" {
  description = "Kubernetes ServiceAccount name bound to the Tempo IRSA role."
  type        = string
  default     = "tempo"
}

variable "tempo_retention_days" {
  description = "S3 lifecycle expiration window (days) for Tempo trace blocks."
  type        = number
  default     = 14
}
