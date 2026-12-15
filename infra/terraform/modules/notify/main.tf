# SNS topic that receives download notifications (FR-7, Q3).
# In AWS an SES-backed subscriber turns messages into e-mail (added with envs/aws in Phase 4);
# locally the topic exists so that publishing is exercised end to end.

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

resource "aws_sns_topic" "notify" {
  name = "${var.name_prefix}-notify"
}

output "topic_arn" {
  value = aws_sns_topic.notify.arn
}
