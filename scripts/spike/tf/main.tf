# Spike (throwaway): S1 (S3, DynamoDB, IAM, Lambda), S8, S9, S13/S14 via Terraform.

terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

variable "endpoint" {
  type    = string
  default = "http://localhost:4566"
}

# Endpoint the Lambda container uses to reach Floci (differs from the host's localhost).
variable "lambda_endpoint" {
  type    = string
  default = "http://host.docker.internal:4566"
}

variable "lambda_zip" {
  type    = string
  default = "../build/function.zip"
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
    apigateway   = var.endpoint
    apigatewayv2 = var.endpoint
    iam          = var.endpoint
    sts          = var.endpoint
  }
}

resource "aws_s3_bucket" "files" {
  bucket        = "spike-tf-bucket"
  force_destroy = true
}

resource "aws_dynamodb_table" "files" {
  name         = "spike-tf-files"
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "pk"

  attribute {
    name = "pk"
    type = "S"
  }

  ttl {
    attribute_name = "ttl"
    enabled        = true
  }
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

resource "aws_iam_role" "lambda" {
  name               = "spike-tf-lambda"
  assume_role_policy = data.aws_iam_policy_document.assume.json
}

resource "aws_lambda_function" "api" {
  function_name    = "spike-tf-api"
  role             = aws_iam_role.lambda.arn
  runtime          = "provided.al2023"
  handler          = "bootstrap"
  architectures    = ["x86_64"]
  filename         = var.lambda_zip
  source_code_hash = filebase64sha256(var.lambda_zip)
  timeout          = 15

  environment {
    variables = {
      SPIKE_TABLE        = aws_dynamodb_table.files.name
      SPIKE_BUCKET       = aws_s3_bucket.files.bucket
      SPIKE_AWS_ENDPOINT = var.lambda_endpoint
      SPIKE_MARKER       = "env-passed"
    }
  }
}

resource "aws_apigatewayv2_api" "http" {
  name          = "spike-tf-http"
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

output "function_name" {
  value = aws_lambda_function.api.function_name
}
