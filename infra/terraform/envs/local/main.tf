# ローカル環境: AWS 呼び出しはすべて Floci に向ける。モジュールに環境分岐は持たせない(D4)。

terraform {
  required_version = ">= 1.6"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 6.0"
    }
  }
}

variable "endpoint" {
  type        = string
  default     = "http://localhost:4566"
  description = "Floci endpoint as seen from the machine running Terraform."
}

variable "lambda_zip" {
  type        = string
  default     = "../../../../backend/build/api.zip"
  description = "Built by scripts/build-lambda.sh."
}

variable "cleanup_zip" {
  type    = string
  default = "../../../../backend/build/cleanup.zip"
}

variable "finalize_zip" {
  type    = string
  default = "../../../../backend/build/finalize.zip"
}

variable "mailer_zip" {
  type    = string
  default = "../../../../backend/build/mailer.zip"
}

variable "mail_from" {
  type    = string
  default = "noreply@okuru.local"
}

variable "web_origin" {
  type        = string
  default     = "http://localhost:5173"
  description = "Origin of the web app (Vite dev server)."
}

provider "aws" {
  region                      = "us-east-1"
  access_key                  = "test"
  secret_key                  = "test"
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  skip_requesting_account_id  = true
  s3_use_path_style           = true

  endpoints {
    s3           = var.endpoint
    dynamodb     = var.endpoint
    lambda       = var.endpoint
    apigatewayv2 = var.endpoint
    iam          = var.endpoint
    sts          = var.endpoint
    sns          = var.endpoint
    sqs          = var.endpoint
    sesv2        = var.endpoint
    scheduler    = var.endpoint
  }
}

module "storage" {
  source = "../../modules/storage"

  name_prefix          = "okuru-local"
  cors_allowed_origins = [var.web_origin]
}

# Floci は SES と同様に、送信元が検証済みかを確認する。ここでは AWS provider でアイデンティティを管理できない。
# skip_requesting_account_id を指定すると ARN にアカウント ID が含まれず、Floci がタグ検索を拒否するため
# である(docs/floci-spike.md)。envs/aws は代わりに aws_sesv2_email_identity を使う。
resource "terraform_data" "mail_identity" {
  triggers_replace = [var.mail_from, var.endpoint]

  provisioner "local-exec" {
    command = "aws sesv2 create-email-identity --email-identity ${var.mail_from} --endpoint-url ${var.endpoint} >/dev/null 2>&1 || true"

    environment = {
      AWS_ACCESS_KEY_ID     = "test"
      AWS_SECRET_ACCESS_KEY = "test"
      AWS_DEFAULT_REGION    = "us-east-1"
    }
  }
}

module "notify" {
  source = "../../modules/notify"

  name_prefix = "okuru-local"
  mailer_zip  = var.mailer_zip
  mail_from   = var.mail_from

  depends_on = [terraform_data.mail_identity]
}

module "api" {
  source = "../../modules/api"

  name_prefix          = "okuru-local"
  notify_topic_arn     = module.notify.topic_arn
  ip_hash_salt         = "local-dev-salt" # シークレットではない: ローカル専用。AWS では SSM から読む(Phase 4)
  lambda_zip           = var.lambda_zip
  files_bucket_name    = module.storage.bucket_name
  files_bucket_arn     = module.storage.bucket_arn
  files_table_name     = module.storage.files_table_name
  files_table_arn      = module.storage.files_table_arn
  events_table_name    = module.storage.events_table_name
  events_table_arn     = module.storage.events_table_arn
  public_base_url      = var.web_origin
  cors_allowed_origins = [var.web_origin]
}

module "workers" {
  source = "../../modules/workers"

  name_prefix       = "okuru-local"
  cleanup_zip       = var.cleanup_zip
  finalize_zip      = var.finalize_zip
  files_bucket_name = module.storage.bucket_name
  files_bucket_arn  = module.storage.bucket_arn
  files_table_name  = module.storage.files_table_name
  files_table_arn   = module.storage.files_table_arn
  events_table_name = module.storage.events_table_name
  events_table_arn  = module.storage.events_table_arn
}

output "api_id" {
  value = module.api.api_id
}

# Floci の invoke URL 形式(スパイク S9)。Vite 開発サーバーは /api をここへ中継する。
output "api_base_url" {
  value = "${var.endpoint}/restapis/${module.api.api_id}/$default/_user_request_"
}

output "files_bucket" {
  value = module.storage.bucket_name
}

output "cleanup_function" {
  value = module.workers.cleanup_function_name
}

output "finalize_queue_url" {
  value = module.workers.finalize_queue_url
}

output "mailer_function" {
  value = module.notify.mailer_function_name
}
