# ダウンロード通知(FR-7、Q3): api が SNS トピックに発行し、それを購読する `mailer`
# Lambda が SES 経由でメールを送る。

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

variable "mailer_zip" {
  type        = string
  description = "Zip containing the `bootstrap` binary of cmd/mailer."
}

variable "architecture" {
  type    = string
  default = "x86_64"

  validation {
    condition     = contains(["x86_64", "arm64"], var.architecture)
    error_message = "architecture must be x86_64 or arm64."
  }
}

variable "mail_from" {
  type        = string
  description = "Sender address. It must belong to a verified SES identity, which the environment creates (on AWS the account must also be out of the SES sandbox to reach arbitrary recipients)."
}

variable "ses_identity_arns" {
  type        = list(string)
  default     = ["*"]
  description = "SES identities the mailer may send from. Environments that create the identity should pass its ARN."
}

resource "aws_sns_topic" "notify" {
  name = "${var.name_prefix}-notify"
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

resource "aws_iam_role" "mailer" {
  name               = "${var.name_prefix}-mailer"
  assume_role_policy = data.aws_iam_policy_document.assume.json
}

data "aws_iam_policy_document" "mailer" {
  statement {
    sid       = "Send"
    actions   = ["ses:SendEmail"]
    resources = var.ses_identity_arns
  }

  statement {
    sid       = "Logs"
    actions   = ["logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["*"]
  }
}

resource "aws_iam_role_policy" "mailer" {
  name   = "${var.name_prefix}-mailer"
  role   = aws_iam_role.mailer.id
  policy = data.aws_iam_policy_document.mailer.json
}

resource "aws_lambda_function" "mailer" {
  function_name    = "${var.name_prefix}-mailer"
  role             = aws_iam_role.mailer.arn
  runtime          = "provided.al2023"
  handler          = "bootstrap"
  architectures    = [var.architecture]
  filename         = var.mailer_zip
  source_code_hash = filebase64sha256(var.mailer_zip)
  memory_size      = 128
  timeout          = 15

  environment {
    variables = {
      APP_MAIL_FROM = var.mail_from
    }
  }
}

resource "aws_lambda_permission" "sns" {
  statement_id  = "AllowSNSInvoke"
  action        = "lambda:InvokeFunction"
  function_name = aws_lambda_function.mailer.function_name
  principal     = "sns.amazonaws.com"
  source_arn    = aws_sns_topic.notify.arn
}

resource "aws_sns_topic_subscription" "mailer" {
  topic_arn = aws_sns_topic.notify.arn
  protocol  = "lambda"
  endpoint  = aws_lambda_function.mailer.arn

  depends_on = [aws_lambda_permission.sns]
}

output "topic_arn" {
  value = aws_sns_topic.notify.arn
}

output "mailer_function_name" {
  value = aws_lambda_function.mailer.function_name
}
