# OPTIONAL CLOUD OVERLAY (AWS EKS)
# Not required for the local `kind` demo (`make up` / `make demo`).
# Do not run `terraform init` / `plan` / `apply` without explicit cloud approval.

terraform {
  required_version = ">= 1.6"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.0"
    }
  }
}

provider "aws" {
  region = var.aws_region

  default_tags {
    tags = local.common_tags
  }
}

locals {
  common_tags = merge(
    {
      Project     = var.project
      Owner       = var.owner
      Environment = var.environment
      ManagedBy   = "terraform"
    },
    var.extra_tags,
  )

  azs = slice(data.aws_availability_zones.available.names, 0, var.az_count)

  private_subnets = [
    for idx in range(var.az_count) : cidrsubnet(var.vpc_cidr, 4, idx)
  ]

  public_subnets = [
    for idx in range(var.az_count) : cidrsubnet(var.vpc_cidr, 4, idx + var.az_count)
  ]
}

data "aws_availability_zones" "available" {
  state = "available"
}

module "vpc" {
  source  = "terraform-aws-modules/vpc/aws"
  version = "~> 5.13"

  name = "${var.cluster_name}-vpc"
  cidr = var.vpc_cidr

  azs             = local.azs
  private_subnets = local.private_subnets
  public_subnets  = local.public_subnets

  enable_nat_gateway   = true
  single_nat_gateway   = var.single_nat_gateway
  enable_dns_hostnames = true
  enable_dns_support   = true

  enable_flow_log                      = true
  create_flow_log_cloudwatch_log_group = true
  create_flow_log_cloudwatch_iam_role  = true

  # Subnet discovery tags for AWS Load Balancer Controller (NLB for Envoy Gateway).
  public_subnet_tags = {
    "kubernetes.io/role/elb" = "1"
  }

  private_subnet_tags = {
    "kubernetes.io/role/internal-elb" = "1"
  }

  tags = local.common_tags
}

module "eks" {
  source  = "terraform-aws-modules/eks/aws"
  version = "~> 20.24"

  cluster_name    = var.cluster_name
  cluster_version = var.kubernetes_version

  vpc_id     = module.vpc.vpc_id
  subnet_ids = module.vpc.private_subnets

  # Least-privilege default: private API endpoint only; no 0.0.0.0/0 public access.
  cluster_endpoint_private_access      = true
  cluster_endpoint_public_access       = var.cluster_endpoint_public_access
  cluster_endpoint_public_access_cidrs = var.cluster_endpoint_public_access_cidrs

  authentication_mode                      = "API"
  enable_cluster_creator_admin_permissions = var.enable_cluster_creator_admin_permissions

  # Enable IAM Roles for Service Accounts (IRSA) alongside optional EKS Pod Identity.
  enable_irsa = true

  # Envelope encryption for Kubernetes Secrets using a dedicated KMS key.
  create_kms_key          = true
  enable_kms_key_rotation = true
  cluster_encryption_config = {
    resources = ["secrets"]
  }

  cluster_enabled_log_types = ["api", "audit", "authenticator", "controllerManager", "scheduler"]

  cluster_addons = {
    coredns = {
      most_recent = true
    }
    kube-proxy = {
      most_recent = true
    }
    vpc-cni = {
      most_recent    = true
      before_compute = true
      # Enforce L3/L4 Kubernetes NetworkPolicies natively (replaces kindnet caveat).
      configuration_values = jsonencode({
        enableNetworkPolicy = "true"
      })
    }
  }

  eks_managed_node_groups = {
    default = {
      name           = "${var.cluster_name}-workers"
      ami_type       = "AL2023_x86_64_STANDARD"
      instance_types = var.node_instance_types
      capacity_type  = var.node_capacity_type

      min_size     = var.node_min_size
      max_size     = var.node_max_size
      desired_size = var.node_desired_size

      # Nodes run exclusively in private subnets with no public IP or SSH access.
      subnet_ids = module.vpc.private_subnets

      # Enforce IMDSv2 to prevent SSRF credential theft from worker pods.
      metadata_options = {
        http_endpoint               = "enabled"
        http_tokens                 = "required"
        http_put_response_hop_limit = 1
      }

      block_device_mappings = {
        xvda = {
          device_name = "/dev/xvda"
          ebs = {
            volume_size           = var.node_disk_size_gb
            volume_type           = "gp3"
            encrypted             = true
            kms_key_id            = var.ebs_kms_key_id
            delete_on_termination = true
          }
        }
      }
    }
  }

  # No SSH key_name and no 0.0.0.0/0 admin ingress rules.
  node_security_group_additional_rules = {}

  tags = local.common_tags
}

# Durable S3 trace storage for Grafana Tempo (replaces local/ephemeral kind storage).
resource "aws_s3_bucket" "tempo_traces" {
  bucket_prefix = "${var.cluster_name}-tempo-"
  force_destroy = false
}

resource "aws_s3_bucket_public_access_block" "tempo_traces" {
  bucket = aws_s3_bucket.tempo_traces.id

  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_server_side_encryption_configuration" "tempo_traces" {
  bucket = aws_s3_bucket.tempo_traces.id

  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_bucket_versioning" "tempo_traces" {
  bucket = aws_s3_bucket.tempo_traces.id

  versioning_configuration {
    status = "Enabled"
  }
}

resource "aws_s3_bucket_lifecycle_configuration" "tempo_traces" {
  bucket = aws_s3_bucket.tempo_traces.id

  rule {
    id     = "expire-traces"
    status = "Enabled"

    filter {}

    expiration {
      days = var.tempo_retention_days
    }

    noncurrent_version_expiration {
      noncurrent_days = var.tempo_retention_days
    }

    abort_incomplete_multipart_upload {
      days_after_initiation = 7
    }
  }
}

data "aws_iam_policy_document" "tempo_tls_only" {
  statement {
    sid    = "DenyInsecureTransport"
    effect = "Deny"

    principals {
      type        = "*"
      identifiers = ["*"]
    }

    actions = ["s3:*"]

    resources = [
      aws_s3_bucket.tempo_traces.arn,
      "${aws_s3_bucket.tempo_traces.arn}/*",
    ]

    condition {
      test     = "Bool"
      variable = "aws:SecureTransport"
      values   = ["false"]
    }
  }
}

resource "aws_s3_bucket_policy" "tempo_traces" {
  bucket = aws_s3_bucket.tempo_traces.id
  policy = data.aws_iam_policy_document.tempo_tls_only.json
}

# Least-privilege IRSA role for Tempo to read/write only the trace bucket.
data "aws_iam_policy_document" "tempo_assume_role" {
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]
    effect  = "Allow"

    principals {
      type        = "Federated"
      identifiers = [module.eks.oidc_provider_arn]
    }

    condition {
      test     = "StringEquals"
      variable = "${module.eks.oidc_provider}:sub"
      values   = ["system:serviceaccount:${var.tempo_namespace}:${var.tempo_service_account_name}"]
    }

    condition {
      test     = "StringEquals"
      variable = "${module.eks.oidc_provider}:aud"
      values   = ["sts.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "tempo_irsa" {
  name_prefix        = "${var.cluster_name}-tempo-"
  assume_role_policy = data.aws_iam_policy_document.tempo_assume_role.json
}

data "aws_iam_policy_document" "tempo_s3_access" {
  statement {
    effect = "Allow"
    actions = [
      "s3:ListBucket",
      "s3:GetBucketLocation",
    ]
    resources = [aws_s3_bucket.tempo_traces.arn]
  }

  statement {
    effect = "Allow"
    actions = [
      "s3:GetObject",
      "s3:PutObject",
      "s3:DeleteObject",
    ]
    resources = ["${aws_s3_bucket.tempo_traces.arn}/*"]
  }
}

resource "aws_iam_role_policy" "tempo_s3_access" {
  name   = "tempo-s3-access"
  role   = aws_iam_role.tempo_irsa.id
  policy = data.aws_iam_policy_document.tempo_s3_access.json
}
