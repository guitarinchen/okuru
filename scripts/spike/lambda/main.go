// Spike Lambda (throwaway): checks S8 (env, DynamoDB, S3 access) and S9 (HTTP entry),
// and S5/S6 (presigned URL generated inside the Lambda container).
package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func handler(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
	path := req.RawPath
	if path == "" {
		path = req.RequestContext.HTTP.Path
	}
	if strings.HasSuffix(path, "/api/health") {
		return respond(200, map[string]any{"status": "ok"})
	}

	out := map[string]any{"path": path}
	// Which AWS_* env vars does Floci inject? (names only, plus endpoint-ish values)
	awsEnv := map[string]string{}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "AWS_") || strings.HasPrefix(k, "FLOCI") || k == "SPIKE_MARKER" {
			if strings.Contains(k, "SECRET") || strings.Contains(k, "TOKEN") {
				v = "<redacted>"
			}
			awsEnv[k] = v
		}
	}
	out["env"] = awsEnv

	endpoint := os.Getenv("SPIKE_AWS_ENDPOINT")
	if endpoint == "" {
		endpoint = os.Getenv("AWS_ENDPOINT_URL")
	}
	out["endpoint_used"] = endpoint

	cfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion("us-east-1"),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")),
	)
	if err != nil {
		out["error"] = "config: " + err.Error()
		return respond(500, out)
	}

	ddb := dynamodb.NewFromConfig(cfg, func(o *dynamodb.Options) {
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
		}
	})
	s3c := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.UsePathStyle = true
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
		}
	})

	table := os.Getenv("SPIKE_TABLE")
	bucket := os.Getenv("SPIKE_BUCKET")

	_, err = ddb.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(table),
		Item:      map[string]ddbtypes.AttributeValue{"pk": &ddbtypes.AttributeValueMemberS{Value: "from-lambda"}},
	})
	out["dynamodb_put"] = errStr(err)

	_, err = s3c.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String("files/from-lambda"),
		Body:   strings.NewReader("hello from lambda"),
	})
	out["s3_put"] = errStr(err)

	// S5/S6: presign GET with ResponseContentDisposition, signed by the SDK.
	ps := s3.NewPresignClient(s3c)
	pre, err := ps.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket:                     aws.String(bucket),
		Key:                        aws.String("files/from-lambda"),
		ResponseContentDisposition: aws.String("attachment; filename*=UTF-8''%E3%83%86%E3%82%B9%E3%83%88.txt"),
	}, s3.WithPresignExpires(5*time.Minute))
	if err != nil {
		out["presign_get"] = "error: " + err.Error()
	} else {
		out["presign_get"] = pre.URL
	}

	// S4: presign PUT with Content-Length signed.
	pput, err := ps.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(bucket),
		Key:           aws.String("files/put-test"),
		ContentLength: aws.Int64(5),
	}, s3.WithPresignExpires(5*time.Minute))
	if err != nil {
		out["presign_put"] = "error: " + err.Error()
	} else {
		out["presign_put"] = pput.URL
	}

	return respond(200, out)
}

func errStr(err error) string {
	if err == nil {
		return "ok"
	}
	return "error: " + err.Error()
}

func respond(code int, v any) (events.APIGatewayV2HTTPResponse, error) {
	b, _ := json.Marshal(v)
	return events.APIGatewayV2HTTPResponse{
		StatusCode: code,
		Headers:    map[string]string{"Content-Type": "application/json"},
		Body:       string(b),
	}, nil
}

func main() { lambda.Start(handler) }
