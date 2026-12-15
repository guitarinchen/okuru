# AWS 環境(D4): envs/local と同じモジュールを、実エンドポイントと AWS にしかない部品
# (ACM、Route 53、SES ドメインアイデンティティ、CloudFront)とともに使う。
#
# 前提: `domain_name` の Route 53 ホストゾーンと `scripts/build-lambda.sh`。
# state は既定ではローカル。共有する場合は S3 バックエンドを使う(docs/architecture.md を参照)。

terraform {
  required_version = ">= 1.6"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 6.0"
    }
    random = {
      source  = "hashicorp/random"
      version = ">= 3.6"
    }
  }
}

variable "region" {
  type    = string
  default = "ap-northeast-1"
}

variable "name_prefix" {
  type        = string
  default     = "okuru"
  description = "Prefix for resource names. S3 bucket names are global, so change it if it is taken."
}

variable "domain_name" {
  type        = string
  description = "Public domain of the service, e.g. okuru.example.com. Share links and CORS use it."
}

variable "hosted_zone_id" {
  type        = string
  description = "Route 53 hosted zone that contains domain_name."
}

variable "mail_from" {
  type        = string
  default     = ""
  description = "Sender address of notification e-mails. Defaults to noreply@<domain_name>."
}

variable "architecture" {
  type    = string
  default = "x86_64"
}

variable "lambda_dir" {
  type    = string
  default = "../../../../backend/build"
}

provider "aws" {
  region = var.region

  default_tags {
    tags = {
      Project = "okuru"
    }
  }
}

# CloudFront は us-east-1 の証明書しか受け付けない。
provider "aws" {
  alias  = "us_east_1"
  region = "us-east-1"

  default_tags {
    tags = {
      Project = "okuru"
    }
  }
}

locals {
  mail_from  = var.mail_from != "" ? var.mail_from : "noreply@${var.domain_name}"
  public_url = "https://${var.domain_name}"
}

# ------------------------------------------------------------------ certificate

resource "aws_acm_certificate" "site" {
  provider          = aws.us_east_1
  domain_name       = var.domain_name
  validation_method = "DNS"

  lifecycle {
    create_before_destroy = true
  }
}

resource "aws_route53_record" "cert_validation" {
  for_each = {
    for o in aws_acm_certificate.site.domain_validation_options : o.domain_name => {
      name   = o.resource_record_name
      type   = o.resource_record_type
      record = o.resource_record_value
    }
  }

  zone_id         = var.hosted_zone_id
  name            = each.value.name
  type            = each.value.type
  records         = [each.value.record]
  ttl             = 60
  allow_overwrite = true
}

resource "aws_acm_certificate_validation" "site" {
  provider                = aws.us_east_1
  certificate_arn         = aws_acm_certificate.site.arn
  validation_record_fqdns = [for r in aws_route53_record.cert_validation : r.fqdn]
}

# ------------------------------------------------------------------------- SES

# DKIM 付きのドメインアイデンティティ。新しいアカウントは SES サンドボックス(検証済みの宛先のみ)から始まる。
# 任意のアドレスへの通知に頼る前に、本番アクセスを申請する。
resource "aws_sesv2_email_identity" "domain" {
  email_identity = var.domain_name
}

resource "aws_route53_record" "dkim" {
  count = 3

  zone_id = var.hosted_zone_id
  name    = "${aws_sesv2_email_identity.domain.dkim_signing_attributes[0].tokens[count.index]}._domainkey.${var.domain_name}"
  type    = "CNAME"
  records = ["${aws_sesv2_email_identity.domain.dkim_signing_attributes[0].tokens[count.index]}.dkim.amazonses.com"]
  ttl     = 600
}

# ---------------------------------------------------------------------- modules

resource "random_password" "ip_hash_salt" {
  length  = 32
  special = false
}

module "storage" {
  source = "../../modules/storage"

  name_prefix          = var.name_prefix
  cors_allowed_origins = [local.public_url]
}

module "notify" {
  source = "../../modules/notify"

  name_prefix       = var.name_prefix
  architecture      = var.architecture
  mailer_zip        = "${var.lambda_dir}/mailer.zip"
  mail_from         = local.mail_from
  ses_identity_arns = [aws_sesv2_email_identity.domain.arn]
}

module "api" {
  source = "../../modules/api"

  name_prefix       = var.name_prefix
  architecture      = var.architecture
  lambda_zip        = "${var.lambda_dir}/api.zip"
  notify_topic_arn  = module.notify.topic_arn
  ip_hash_salt      = random_password.ip_hash_salt.result
  files_bucket_name = module.storage.bucket_name
  files_bucket_arn  = module.storage.bucket_arn
  files_table_name  = module.storage.files_table_name
  files_table_arn   = module.storage.files_table_arn
  events_table_name = module.storage.events_table_name
  events_table_arn  = module.storage.events_table_arn
  public_base_url   = local.public_url

  # すべてのトラフィックは CloudFront 経由で API に届く。CloudFront がこのヘッダーを自分で付与する。
  extra_environment = {
    APP_CLIENT_IP_HEADER = "CloudFront-Viewer-Address"
  }
}

module "workers" {
  source = "../../modules/workers"

  name_prefix       = var.name_prefix
  architecture      = var.architecture
  cleanup_zip       = "${var.lambda_dir}/cleanup.zip"
  finalize_zip      = "${var.lambda_dir}/finalize.zip"
  files_bucket_name = module.storage.bucket_name
  files_bucket_arn  = module.storage.bucket_arn
  files_table_name  = module.storage.files_table_name
  files_table_arn   = module.storage.files_table_arn
  events_table_name = module.storage.events_table_name
  events_table_arn  = module.storage.events_table_arn
}

module "web" {
  source = "../../modules/web"

  name_prefix     = var.name_prefix
  aliases         = [var.domain_name]
  certificate_arn = aws_acm_certificate_validation.site.certificate_arn
  api_domain      = replace(module.api.api_endpoint, "https://", "")
}

resource "aws_route53_record" "site" {
  for_each = toset(["A", "AAAA"])

  zone_id = var.hosted_zone_id
  name    = var.domain_name
  type    = each.value

  alias {
    name                   = module.web.distribution_domain
    zone_id                = module.web.distribution_zone_id
    evaluate_target_health = false
  }
}

output "url" {
  value = local.public_url
}

output "web_bucket" {
  value = module.web.bucket_name
}

output "distribution_id" {
  value = module.web.distribution_id
}

output "files_bucket" {
  value = module.storage.bucket_name
}

output "mail_from" {
  value = local.mail_from
}
