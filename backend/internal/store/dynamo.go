// Package store は、domain のインターフェースを AWS(DynamoDB、S3)上に実装する。
package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"okuru/backend/internal/domain"
)

const sweepPartition = "SWEEP"

// record は、domain.File の DynamoDB 上の表現(docs/data-model.md)。
type record struct {
	FileID             string `dynamodbav:"file_id"`
	Status             string `dynamodbav:"status"`
	S3Key              string `dynamodbav:"s3_key"`
	Filename           string `dynamodbav:"filename"`
	ContentType        string `dynamodbav:"content_type"`
	Size               int64  `dynamodbav:"size"`
	Encrypted          bool   `dynamodbav:"encrypted"`
	RequestedExpiresIn int64  `dynamodbav:"requested_expires_in"`
	ExpiresAt          int64  `dynamodbav:"expires_at"`
	MaxDownloads       *int64 `dynamodbav:"max_downloads,omitempty"`
	DownloadCount      int64  `dynamodbav:"download_count"`
	ManageSecretHash   string `dynamodbav:"manage_secret_hash"`
	CreatedAt          int64  `dynamodbav:"created_at"`
	GSI1PK             string `dynamodbav:"gsi1pk,omitempty"`
	GSI1SK             int64  `dynamodbav:"gsi1sk,omitempty"`
}

func toRecord(f *domain.File) record {
	return record{
		FileID: f.FileID, Status: string(f.Status), S3Key: f.S3Key, Filename: f.Filename,
		ContentType: f.ContentType, Size: f.Size, Encrypted: f.Encrypted,
		RequestedExpiresIn: f.RequestedExpiresIn, ExpiresAt: f.ExpiresAt,
		MaxDownloads: f.MaxDownloads, DownloadCount: f.DownloadCount,
		ManageSecretHash: f.ManageSecretHash, CreatedAt: f.CreatedAt,
		GSI1PK: sweepPartition, GSI1SK: f.ExpiresAt,
	}
}

func (r record) toFile() *domain.File {
	return &domain.File{
		FileID: r.FileID, Status: domain.Status(r.Status), S3Key: r.S3Key, Filename: r.Filename,
		ContentType: r.ContentType, Size: r.Size, Encrypted: r.Encrypted,
		RequestedExpiresIn: r.RequestedExpiresIn, ExpiresAt: r.ExpiresAt,
		MaxDownloads: r.MaxDownloads, DownloadCount: r.DownloadCount,
		ManageSecretHash: r.ManageSecretHash, CreatedAt: r.CreatedAt,
	}
}

// Files は、DynamoDB 上で domain.FileStore を実装する。
type Files struct {
	client *dynamodb.Client
	table  string
}

func NewFiles(client *dynamodb.Client, table string) *Files {
	return &Files{client: client, table: table}
}

var _ domain.FileStore = (*Files)(nil)

func key(id string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"file_id": &types.AttributeValueMemberS{Value: id}}
}

func num(n int64) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: fmt.Sprint(n)}
}

func str(s string) types.AttributeValue { return &types.AttributeValueMemberS{Value: s} }

func isConditionFailed(err error) bool {
	var ccf *types.ConditionalCheckFailedException
	return errors.As(err, &ccf)
}

// Create は AP2 を実装する。
func (s *Files) Create(ctx context.Context, f *domain.File) error {
	item, err := attributevalue.MarshalMap(toRecord(f))
	if err != nil {
		return err
	}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName:           aws.String(s.table),
		Item:                item,
		ConditionExpression: aws.String("attribute_not_exists(file_id)"),
	})
	if isConditionFailed(err) {
		return domain.ErrConditionFailed
	}
	return err
}

// Get は AP1 を実装する。create 直後の complete が動くよう、強い整合性の読み取りを使う。
func (s *Files) Get(ctx context.Context, id string) (*domain.File, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(s.table),
		Key:            key(id),
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return nil, err
	}
	if out.Item == nil {
		return nil, domain.ErrNotFound
	}
	var r record
	if err := attributevalue.UnmarshalMap(out.Item, &r); err != nil {
		return nil, err
	}
	return r.toFile(), nil
}

// Activate implements AP3.
func (s *Files) Activate(ctx context.Context, id string, expiresAt, now int64) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:           aws.String(s.table),
		Key:                 key(id),
		UpdateExpression:    aws.String("SET #status = :active, expires_at = :exp, gsi1sk = :exp"),
		ConditionExpression: aws.String("#status = :pending AND expires_at > :now"),
		ExpressionAttributeNames: map[string]string{
			"#status": "status",
		},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":active":  str(string(domain.StatusActive)),
			":pending": str(string(domain.StatusPending)),
			":exp":     num(expiresAt),
			":now":     num(now),
		},
	})
	if isConditionFailed(err) {
		return domain.ErrConditionFailed
	}
	return err
}

// ConsumeDownload implements AP4. The password lock condition is added in Phase 2.
func (s *Files) ConsumeDownload(ctx context.Context, id string, now int64) (*domain.File, error) {
	out, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:        aws.String(s.table),
		Key:              key(id),
		UpdateExpression: aws.String("ADD download_count :one"),
		ConditionExpression: aws.String("#status = :active AND expires_at > :now " +
			"AND (attribute_not_exists(max_downloads) OR download_count < max_downloads)"),
		ExpressionAttributeNames: map[string]string{"#status": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":one":    num(1),
			":active": str(string(domain.StatusActive)),
			":now":    num(now),
		},
		ReturnValues: types.ReturnValueAllNew,
	})
	if isConditionFailed(err) {
		return nil, domain.ErrConditionFailed
	}
	if err != nil {
		return nil, err
	}
	var r record
	if err := attributevalue.UnmarshalMap(out.Attributes, &r); err != nil {
		return nil, err
	}
	return r.toFile(), nil
}

// ShortenExpiry は、expires_at(と gsi1sk)が soon より後なら soon に引き下げる。
func (s *Files) ShortenExpiry(ctx context.Context, id string, soon int64) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 aws.String(s.table),
		Key:                       key(id),
		UpdateExpression:          aws.String("SET expires_at = :soon, gsi1sk = :soon"),
		ConditionExpression:       aws.String("expires_at > :soon"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":soon": num(soon)},
	})
	if isConditionFailed(err) {
		return nil // すでにそれより早く期限が来る
	}
	return err
}
