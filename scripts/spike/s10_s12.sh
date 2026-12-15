#!/usr/bin/env bash
# Spike S10 (EventBridge Scheduler), S11 (SNS), S12 (S3 ObjectCreated -> SQS) on Floci.
# Scheduler target is an SQS queue instead of Lambda: it tests that the schedule fires;
# the Lambda target uses the same mechanism. Throwaway script.
# Usage: bash scripts/spike/s10_s12.sh
set -u

export AWS_ENDPOINT_URL=${AWS_ENDPOINT_URL:-http://localhost:4566}
export AWS_DEFAULT_REGION=us-east-1
export AWS_ACCESS_KEY_ID=test
export AWS_SECRET_ACCESS_KEY=test
export AWS_PAGER=""

pass() { echo "PASS: $*"; }
fail() { echo "FAIL: $*"; }
info() { echo "INFO: $*"; }

tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
acct=000000000000
B=spike-events-bucket

recv() { # queue-url wait-seconds -> prints message bodies
  aws sqs receive-message --queue-url "$1" --max-number-of-messages 10 --wait-time-seconds "$2" \
    --query 'Messages[].Body' --output json 2>&1
}

echo "== S11: SNS =="
topic=$(aws sns create-topic --name spike-topic --query TopicArn --output text) || { fail "S11 create-topic"; }
q11=$(aws sqs create-queue --queue-name spike-sns-q --query QueueUrl --output text)
q11arn="arn:aws:sqs:us-east-1:$acct:spike-sns-q"
aws sns subscribe --topic-arn "$topic" --protocol sqs --notification-endpoint "$q11arn" >/dev/null \
  && pass "S11 subscribe (sqs)" || fail "S11 subscribe"
aws sns publish --topic-arn "$topic" --message '{"event":"downloaded"}' --query MessageId --output text >/dev/null \
  && pass "S11 publish" || fail "S11 publish"
out=$(recv "$q11" 3)
echo "$out" | grep -q downloaded && pass "S11 message delivered to subscribed SQS" || { fail "S11 delivery"; echo "$out"; }

echo "== S12: S3 ObjectCreated -> SQS =="
q12=$(aws sqs create-queue --queue-name spike-s3-q --query QueueUrl --output text)
q12arn="arn:aws:sqs:us-east-1:$acct:spike-s3-q"
aws s3 mb "s3://$B" >/dev/null 2>&1
cat > "$tmp/notif.json" <<EOF
{"QueueConfigurations":[{"QueueArn":"$q12arn","Events":["s3:ObjectCreated:*"],"Filter":{"Key":{"FilterRules":[{"Name":"prefix","Value":"files/"}]}}}]}
EOF
aws s3api put-bucket-notification-configuration --bucket "$B" --notification-configuration "file://$tmp/notif.json" \
  && pass "S12 put-bucket-notification-configuration accepted" || fail "S12 put-bucket-notification-configuration"
echo hi > "$tmp/o.txt"
aws s3api put-object --bucket "$B" --key files/notify-test --body "$tmp/o.txt" >/dev/null
out=$(recv "$q12" 5)
if echo "$out" | grep -q 'files/notify-test'; then
  pass "S12 ObjectCreated message arrived in SQS"
  echo "$out" | jq -r '.[0]' | jq -c '.Records[0] | {eventName, key: .s3.object.key, size: .s3.object.size}' 2>/dev/null
else
  fail "S12 no S3 event in SQS"; echo "$out"
fi
aws s3api put-object --bucket "$B" --key other/ignored --body "$tmp/o.txt" >/dev/null
out=$(recv "$q12" 2)
echo "$out" | grep -q 'other/ignored' && fail "S12 prefix filter not applied" || pass "S12 prefix filter applied (other/ not delivered)"
info "S12 SQS -> Lambda (event source mapping) not tested here; needs a Lambda"

echo "== S10: EventBridge Scheduler (target: SQS, rate(1 minute)) =="
q10=$(aws sqs create-queue --queue-name spike-sched-q --query QueueUrl --output text)
q10arn="arn:aws:sqs:us-east-1:$acct:spike-sched-q"
role="arn:aws:iam::$acct:role/spike-scheduler"
aws iam create-role --role-name spike-scheduler --assume-role-policy-document \
  '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"scheduler.amazonaws.com"},"Action":"sts:AssumeRole"}]}' >/dev/null 2>&1
aws scheduler delete-schedule --name spike-schedule >/dev/null 2>&1
aws scheduler create-schedule --name spike-schedule --schedule-expression 'rate(1 minute)' \
  --flexible-time-window Mode=OFF \
  --target "{\"Arn\":\"$q10arn\",\"RoleArn\":\"$role\",\"Input\":\"{\\\"job\\\":\\\"cleanup\\\"}\"}" \
  --query ScheduleArn --output text \
  && pass "S10 create-schedule accepted" || fail "S10 create-schedule"
info "waiting up to 150s for the first firing..."
got=""
for i in 1 2 3; do
  out=$(recv "$q10" 50)
  if echo "$out" | grep -q cleanup; then got=1; break; fi
done
[ -n "$got" ] && pass "S10 schedule fired (message in SQS)" || fail "S10 schedule did not fire within 150s"
aws scheduler delete-schedule --name spike-schedule >/dev/null 2>&1

echo "== done =="
