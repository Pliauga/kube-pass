output "cluster_name" {
  description = "EKS cluster name."
  value       = module.eks.cluster_name
}

output "cluster_endpoint" {
  description = "EKS Kubernetes API server endpoint."
  value       = module.eks.cluster_endpoint
}

output "cluster_oidc_provider_arn" {
  description = "OIDC provider ARN used by IRSA trust policies."
  value       = module.eks.oidc_provider_arn
}

output "vpc_id" {
  description = "VPC ID hosting the EKS cluster."
  value       = module.vpc.vpc_id
}

output "private_subnet_ids" {
  description = "Private subnet IDs running worker nodes."
  value       = module.vpc.private_subnets
}

output "tempo_s3_bucket_name" {
  description = "S3 bucket name for Tempo trace storage."
  value       = aws_s3_bucket.tempo_traces.id
}

output "tempo_irsa_role_arn" {
  description = "IAM role ARN to annotate on the Tempo ServiceAccount (eks.amazonaws.com/role-arn)."
  value       = aws_iam_role.tempo_irsa.arn
}

output "kubeconfig_command" {
  description = "Command to configure kubectl for this cluster after an approved apply."
  value       = "aws eks update-kubeconfig --region ${var.aws_region} --name ${module.eks.cluster_name}"
}
