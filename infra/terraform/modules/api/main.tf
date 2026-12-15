# API Gateway HTTP API(payload 2.0、ANY /{proxy+})の背後に置く Lambda `api`。Q2 は確定済み(スパイク S9)。

terraform {
  required_version = ">= 1.6"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 6.0"
    }
  }
}

variable "name_prefix" {
  type = string
}

variable "lambda_zip" {
  type        = string
  description = "Path to the zip containing the `bootstrap` binary."
}

variable "architecture" {
  type        = string
  default     = "x86_64"
  description = "Lambda architecture (D2). Must match the GOARCH used to build the zip."

  validation {
    condition     = contains(["x86_64", "arm64"], var.architecture)
    error_message = "architecture must be x86_64 or arm64."
  }
}

# argon2id は 1 ハッシュあたり 64 MiB を使う。Lambda の CPU はメモリに比例するため、メモリを増やすとハッシュも速くなる。
# AWS 上で調整する(docs/architecture.md)。
variable "memory_size" {
  type    = number
  default = 512
}

variable "notify_topic_arn" {
  type        = string
  default     = ""
  description = "SNS topic for download notifications. Empty means notifications are only logged."
}

variable "ip_hash_salt" {
  type        = string
  sensitive   = true
  description = "Salt for hashing client IPs in the history (NFR-4)."
}

variable "timeout" {
  type    = number
  default = 15
}

variable "files_bucket_name" {
  type = string
}

variable "files_bucket_arn" {
  type = string
}

variable "files_table_name" {
  type = string
}

variable "files_table_arn" {
  type = string
}

variable "events_table_name" {
  type = string
}

variable "events_table_arn" {
  type = string
}

variable "public_base_url" {
  type        = string
  description = "Base URL of the web app; used to build share links."
}

variable "cors_allowed_origins" {
  type        = list(string)
  default     = []
  description = "Origins allowed to call the API cross-origin (e.g. the Vite dev server)."
}

variable "extra_environment" {
  type        = map(string)
  default     = {}
  description = "Additional Lambda environment variables (limits etc.)."
}

data "aws_iam_policy_document" "assume" {
  statement {
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "api" {
  name               = "${var.name_prefix}-api"
  assume_role_policy = data.aws_iam_policy_document.assume.json
}

data "aws_iam_policy_document" "api" {
  statement {
    sid       = "FilesTable"
    actions   = ["dynamodb:GetItem", "dynamodb:PutItem", "dynamodb:UpdateItem"]
    resources = [var.files_table_arn]
  }

  statement {
    sid       = "EventsTable"
    actions   = ["dynamodb:PutItem", "dynamodb:Query"]
    resources = [var.events_table_arn]
  }

  # HeadObject には s3:GetObject が必要。presigned URL はこのロールの認証情報で署名するため、
  # PutObject(アップロード)と GetObject(ダウンロード)も必要。
  statement {
    sid       = "FilesObjects"
    actions   = ["s3:PutObject", "s3:GetObject", "s3:DeleteObject"]
    resources = ["${var.files_bucket_arn}/files/*"]
  }

  dynamic "statement" {
    for_each = var.notify_topic_arn == "" ? [] : [var.notify_topic_arn]

    content {
      sid       = "Notify"
      actions   = ["sns:Publish"]
      resources = [statement.value]
    }
  }

  statement {
    sid       = "Logs"
    actions   = ["logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["*"]
  }
}

resource "aws_iam_role_policy" "api" {
  name   = "${var.name_prefix}-api"
  role   = aws_iam_role.api.id
  policy = data.aws_iam_policy_document.api.json
}

resource "aws_lambda_function" "api" {
  function_name    = "${var.name_prefix}-api"
  role             = aws_iam_role.api.arn
  runtime          = "provided.al2023"
  handler          = "bootstrap"
  architectures    = [var.architecture]
  filename         = var.lambda_zip
  source_code_hash = filebase64sha256(var.lambda_zip)
  memory_size      = var.memory_size
  timeout          = var.timeout

  environment {
    variables = merge(
      {
        APP_FILES_BUCKET    = var.files_bucket_name
        APP_FILES_TABLE     = var.files_table_name
        APP_EVENTS_TABLE    = var.events_table_name
        APP_PUBLIC_BASE_URL = var.public_base_url
        APP_CORS_ORIGINS    = join(",", var.cors_allowed_origins)
        APP_IP_HASH_SALT    = var.ip_hash_salt
      },
      var.notify_topic_arn == "" ? {} : { APP_NOTIFY_TOPIC_ARN = var.notify_topic_arn },
      var.extra_environment,
    )
  }
}

resource "aws_apigatewayv2_api" "http" {
  name          = "${var.name_prefix}-http"
  protocol_type = "HTTP"
}

resource "aws_apigatewayv2_integration" "lambda" {
  api_id                 = aws_apigatewayv2_api.http.id
  integration_type       = "AWS_PROXY"
  integration_uri        = aws_lambda_function.api.invoke_arn
  payload_format_version = "2.0"
}

resource "aws_apigatewayv2_route" "proxy" {
  api_id    = aws_apigatewayv2_api.http.id
  route_key = "ANY /{proxy+}"
  target    = "integrations/${aws_apigatewayv2_integration.lambda.id}"
}

resource "aws_apigatewayv2_stage" "default" {
  api_id      = aws_apigatewayv2_api.http.id
  name        = "$default"
  auto_deploy = true
}

resource "aws_lambda_permission" "apigw" {
  statement_id  = "AllowAPIGatewayInvoke"
  action        = "lambda:InvokeFunction"
  function_name = aws_lambda_function.api.function_name
  principal     = "apigateway.amazonaws.com"
  source_arn    = "${aws_apigatewayv2_api.http.execution_arn}/*/*"
}

output "api_id" {
  value = aws_apigatewayv2_api.http.id
}

output "api_endpoint" {
  description = "Invoke URL on real AWS. On Floci use the local URL from envs/local."
  value       = aws_apigatewayv2_api.http.api_endpoint
}

output "function_name" {
  value = aws_lambda_function.api.function_name
}
