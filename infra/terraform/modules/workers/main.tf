# 非同期ワーカー(docs/architecture.md §3.3、§3.4):
#   cleanup:  EventBridge Scheduler -> Lambda。期限切れ・上限到達・放棄されたファイルを削除する。
#   finalize: S3 ObjectCreated -> SQS -> Lambda。アップロードの SHA-256 を記録する。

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

variable "cleanup_zip" {
  type        = string
  description = "Zip containing the `bootstrap` binary of cmd/cleanup."
}

variable "finalize_zip" {
  type        = string
  description = "Zip containing the `bootstrap` binary of cmd/finalize."
}

variable "architecture" {
  type    = string
  default = "x86_64"

  validation {
    condition     = contains(["x86_64", "arm64"], var.architecture)
    error_message = "architecture must be x86_64 or arm64."
  }
}

variable "schedule_expression" {
  type        = string
  default     = "rate(5 minutes)"
  description = "How often cleanup runs."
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

locals {
  common_env = {
    APP_FILES_BUCKET = var.files_bucket_name
    APP_FILES_TABLE  = var.files_table_name
    APP_EVENTS_TABLE = var.events_table_name
  }
}

data "aws_iam_policy_document" "lambda_assume" {
  statement {
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
  }
}

# ---------------------------------------------------------------- cleanup

resource "aws_iam_role" "cleanup" {
  name               = "${var.name_prefix}-cleanup"
  assume_role_policy = data.aws_iam_policy_document.lambda_assume.json
}

data "aws_iam_policy_document" "cleanup" {
  statement {
    sid       = "FilesTable"
    actions   = ["dynamodb:UpdateItem"]
    resources = [var.files_table_arn]
  }

  statement {
    sid       = "SweepIndex"
    actions   = ["dynamodb:Query"]
    resources = ["${var.files_table_arn}/index/gsi1"]
  }

  statement {
    sid       = "EventsTable"
    actions   = ["dynamodb:PutItem"]
    resources = [var.events_table_arn]
  }

  statement {
    sid       = "FilesObjects"
    actions   = ["s3:DeleteObject"]
    resources = ["${var.files_bucket_arn}/files/*"]
  }

  statement {
    sid       = "Logs"
    actions   = ["logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["*"]
  }
}

resource "aws_iam_role_policy" "cleanup" {
  name   = "${var.name_prefix}-cleanup"
  role   = aws_iam_role.cleanup.id
  policy = data.aws_iam_policy_document.cleanup.json
}

resource "aws_lambda_function" "cleanup" {
  function_name    = "${var.name_prefix}-cleanup"
  role             = aws_iam_role.cleanup.arn
  runtime          = "provided.al2023"
  handler          = "bootstrap"
  architectures    = [var.architecture]
  filename         = var.cleanup_zip
  source_code_hash = filebase64sha256(var.cleanup_zip)
  memory_size      = 256
  timeout          = 120

  # 同時実行は 1 つだけにする。掃除が 2 つ重なっても同じ行を取り合うだけになる。
  reserved_concurrent_executions = 1

  environment {
    variables = local.common_env
  }
}

data "aws_iam_policy_document" "scheduler_assume" {
  statement {
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["scheduler.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "scheduler" {
  name               = "${var.name_prefix}-scheduler"
  assume_role_policy = data.aws_iam_policy_document.scheduler_assume.json
}

resource "aws_iam_role_policy" "scheduler" {
  name = "${var.name_prefix}-scheduler"
  role = aws_iam_role.scheduler.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = "lambda:InvokeFunction"
      Resource = aws_lambda_function.cleanup.arn
    }]
  })
}

resource "aws_scheduler_schedule" "cleanup" {
  name                = "${var.name_prefix}-cleanup"
  schedule_expression = var.schedule_expression

  flexible_time_window {
    mode = "OFF"
  }

  target {
    arn      = aws_lambda_function.cleanup.arn
    role_arn = aws_iam_role.scheduler.arn
    input    = "{}"
  }
}

# --------------------------------------------------------------- finalize

resource "aws_sqs_queue" "finalize_dlq" {
  name                      = "${var.name_prefix}-finalize-dlq"
  message_retention_seconds = 1209600
}

resource "aws_sqs_queue" "finalize" {
  name = "${var.name_prefix}-finalize"
  # Lambda のタイムアウト以上にする。そうしないと、処理中のメッセージが再配信される。
  visibility_timeout_seconds = 360

  redrive_policy = jsonencode({
    deadLetterTargetArn = aws_sqs_queue.finalize_dlq.arn
    maxReceiveCount     = 5
  })
}

data "aws_iam_policy_document" "finalize_queue" {
  statement {
    sid       = "AllowS3"
    actions   = ["sqs:SendMessage"]
    resources = [aws_sqs_queue.finalize.arn]

    principals {
      type        = "Service"
      identifiers = ["s3.amazonaws.com"]
    }

    condition {
      test     = "ArnEquals"
      variable = "aws:SourceArn"
      values   = [var.files_bucket_arn]
    }
  }
}

resource "aws_sqs_queue_policy" "finalize" {
  queue_url = aws_sqs_queue.finalize.id
  policy    = data.aws_iam_policy_document.finalize_queue.json
}

resource "aws_s3_bucket_notification" "finalize" {
  bucket = var.files_bucket_name

  queue {
    queue_arn     = aws_sqs_queue.finalize.arn
    events        = ["s3:ObjectCreated:*"]
    filter_prefix = "files/"
  }

  depends_on = [aws_sqs_queue_policy.finalize]
}

resource "aws_iam_role" "finalize" {
  name               = "${var.name_prefix}-finalize"
  assume_role_policy = data.aws_iam_policy_document.lambda_assume.json
}

data "aws_iam_policy_document" "finalize" {
  statement {
    sid       = "FilesTable"
    actions   = ["dynamodb:GetItem", "dynamodb:UpdateItem"]
    resources = [var.files_table_arn]
  }

  statement {
    sid       = "FilesObjects"
    actions   = ["s3:GetObject"]
    resources = ["${var.files_bucket_arn}/files/*"]
  }

  statement {
    sid       = "Queue"
    actions   = ["sqs:ReceiveMessage", "sqs:DeleteMessage", "sqs:GetQueueAttributes"]
    resources = [aws_sqs_queue.finalize.arn]
  }

  statement {
    sid       = "Logs"
    actions   = ["logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["*"]
  }
}

resource "aws_iam_role_policy" "finalize" {
  name   = "${var.name_prefix}-finalize"
  role   = aws_iam_role.finalize.id
  policy = data.aws_iam_policy_document.finalize.json
}

resource "aws_lambda_function" "finalize" {
  function_name    = "${var.name_prefix}-finalize"
  role             = aws_iam_role.finalize.arn
  runtime          = "provided.al2023"
  handler          = "bootstrap"
  architectures    = [var.architecture]
  filename         = var.finalize_zip
  source_code_hash = filebase64sha256(var.finalize_zip)
  memory_size      = 256
  timeout          = 60

  environment {
    variables = local.common_env
  }
}

resource "aws_lambda_event_source_mapping" "finalize" {
  event_source_arn = aws_sqs_queue.finalize.arn
  function_name    = aws_lambda_function.finalize.arn
  batch_size       = 10
}

output "cleanup_function_name" {
  value = aws_lambda_function.cleanup.function_name
}

output "finalize_function_name" {
  value = aws_lambda_function.finalize.function_name
}

output "finalize_queue_url" {
  value = aws_sqs_queue.finalize.id
}

output "finalize_dlq_url" {
  value = aws_sqs_queue.finalize_dlq.id
}
