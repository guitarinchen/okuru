# Web 配信: S3(プライベート、Origin Access Control 経由)+ CloudFront。
# 1 つのドメインで SPA と API の両方を配信する(`/api/*` は API Gateway へ)。そのため SPA は、
# ローカルの Vite プロキシ越しと全く同じく、同一オリジンの相対パスを使い続けられる。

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

variable "aliases" {
  type        = list(string)
  description = "Domain names served by the distribution."
}

variable "certificate_arn" {
  type        = string
  description = "ACM certificate (must be in us-east-1) covering the aliases."
}

variable "api_domain" {
  type        = string
  description = "Host name of the API Gateway endpoint, without scheme (id.execute-api.region.amazonaws.com)."
}

variable "price_class" {
  type    = string
  default = "PriceClass_200"
}

# AWS マネージドポリシー(ID は固定)。
locals {
  cache_optimized     = "658327ea-f89d-4fab-a63d-7e88639e58f6" # Managed-CachingOptimized
  cache_disabled      = "4135ea2d-6df8-4b3d-9f69-d3d3b0f8fd4d" # Managed-CachingDisabled
  security_headers    = "67f7725c-6f97-4210-82d7-5512b31e9d03" # Managed-SecurityHeadersPolicy
  s3_origin_id        = "web"
  api_origin_id       = "api"
  all_http_methods    = ["DELETE", "GET", "HEAD", "OPTIONS", "PATCH", "POST", "PUT"]
  cached_http_methods = ["GET", "HEAD"]
}

resource "aws_s3_bucket" "site" {
  bucket        = "${var.name_prefix}-web"
  force_destroy = true
}

resource "aws_s3_bucket_public_access_block" "site" {
  bucket                  = aws_s3_bucket.site.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_server_side_encryption_configuration" "site" {
  bucket = aws_s3_bucket.site.id

  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_cloudfront_origin_access_control" "site" {
  name                              = "${var.name_prefix}-web"
  origin_access_control_origin_type = "s3"
  signing_behavior                  = "always"
  signing_protocol                  = "sigv4"
}

# クライアント側ルーティング: 静的アセット以外のパスはすべて index.html を返す。静的アセットは
# /assets/* とルート直下のファイル(favicon など)。管理リンクは /m/{id}.{secret} の形なので、
# 「ドットを含む」は判定条件にできない点に注意。これは web ビヘイビアのみに付ける viewer-request 関数である。
# ディストリビューション全体の 404 -> index.html エラーレスポンスにすると、
# API が返す本物の 404 まで書き換えてしまう。
resource "aws_cloudfront_function" "spa" {
  name    = "${var.name_prefix}-spa-rewrite"
  runtime = "cloudfront-js-2.0"
  publish = true
  code    = <<-JS
    function handler(event) {
      var request = event.request;
      var uri = request.uri;
      if (uri.indexOf('/assets/') === 0 || /^\/[^\/]+\.[A-Za-z0-9]+$/.test(uri)) {
        return request;
      }
      request.uri = '/index.html';
      return request;
    }
  JS
}

# API が必要とするのは呼び出し元の bearer トークンと閲覧者のアドレス(ハッシュ化した履歴用)だけ。
# Host ヘッダーは意図的に転送しない。API Gateway は自分の Host を必要とするため。
resource "aws_cloudfront_origin_request_policy" "api" {
  name = "${var.name_prefix}-api"

  cookies_config {
    cookie_behavior = "none"
  }

  query_strings_config {
    query_string_behavior = "all"
  }

  headers_config {
    header_behavior = "whitelist"

    headers {
      items = [
        "Authorization",
        "Content-Type",
        "Origin",
        "Accept",
        "User-Agent",
        "CloudFront-Viewer-Address",
      ]
    }
  }
}

resource "aws_cloudfront_distribution" "this" {
  enabled             = true
  is_ipv6_enabled     = true
  http_version        = "http2and3"
  default_root_object = "index.html"
  aliases             = var.aliases
  price_class         = var.price_class

  origin {
    origin_id                = local.s3_origin_id
    domain_name              = aws_s3_bucket.site.bucket_regional_domain_name
    origin_access_control_id = aws_cloudfront_origin_access_control.site.id
  }

  origin {
    origin_id   = local.api_origin_id
    domain_name = var.api_domain

    custom_origin_config {
      http_port              = 80
      https_port             = 443
      origin_protocol_policy = "https-only"
      origin_ssl_protocols   = ["TLSv1.2"]
    }
  }

  default_cache_behavior {
    target_origin_id           = local.s3_origin_id
    viewer_protocol_policy     = "redirect-to-https"
    allowed_methods            = local.cached_http_methods
    cached_methods             = local.cached_http_methods
    cache_policy_id            = local.cache_optimized
    response_headers_policy_id = local.security_headers
    compress                   = true

    function_association {
      event_type   = "viewer-request"
      function_arn = aws_cloudfront_function.spa.arn
    }
  }

  ordered_cache_behavior {
    path_pattern             = "/api/*"
    target_origin_id         = local.api_origin_id
    viewer_protocol_policy   = "https-only"
    allowed_methods          = local.all_http_methods
    cached_methods           = local.cached_http_methods
    cache_policy_id          = local.cache_disabled
    origin_request_policy_id = aws_cloudfront_origin_request_policy.api.id
    compress                 = true
  }

  restrictions {
    geo_restriction {
      restriction_type = "none"
    }
  }

  viewer_certificate {
    acm_certificate_arn      = var.certificate_arn
    ssl_support_method       = "sni-only"
    minimum_protocol_version = "TLSv1.2_2021"
  }
}

data "aws_iam_policy_document" "site" {
  statement {
    sid       = "AllowCloudFront"
    actions   = ["s3:GetObject"]
    resources = ["${aws_s3_bucket.site.arn}/*"]

    principals {
      type        = "Service"
      identifiers = ["cloudfront.amazonaws.com"]
    }

    condition {
      test     = "StringEquals"
      variable = "AWS:SourceArn"
      values   = [aws_cloudfront_distribution.this.arn]
    }
  }
}

resource "aws_s3_bucket_policy" "site" {
  bucket = aws_s3_bucket.site.id
  policy = data.aws_iam_policy_document.site.json
}

output "bucket_name" {
  value = aws_s3_bucket.site.bucket
}

output "distribution_id" {
  value = aws_cloudfront_distribution.this.id
}

output "distribution_domain" {
  value = aws_cloudfront_distribution.this.domain_name
}

output "distribution_zone_id" {
  value = aws_cloudfront_distribution.this.hosted_zone_id
}
