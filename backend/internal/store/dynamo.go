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
	SHA256             string `dynamodbav:"sha256,omitempty"`
	Encrypted          bool   `dynamodbav:"encrypted"`
	RequestedExpiresIn int64  `dynamodbav:"requested_expires_in"`
	ExpiresAt          int64  `dynamodbav:"expires_at"`
	MaxDownloads       *int64 `dynamodbav:"max_downloads,omitempty"`
	DownloadCount      int64  `dynamodbav:"download_count"`
	PasswordHash       string `dynamodbav:"password_hash,omitempty"`
	FailedAttempts     int64  `dynamodbav:"failed_attempts,omitempty"`
	LockedUntil        int64  `dynamodbav:"locked_until,omitempty"`
	ManageSecretHash   string `dynamodbav:"manage_secret_hash"`
	NotifyTarget       string `dynamodbav:"notify_target,omitempty"`
	CreatedAt          int64  `dynamodbav:"created_at"`
	DeletedAt          int64  `dynamodbav:"deleted_at,omitempty"`
	DeletedReason      string `dynamodbav:"deleted_reason,omitempty"`
	GSI1PK             string `dynamodbav:"gsi1pk,omitempty"`
	GSI1SK             int64  `dynamodbav:"gsi1sk,omitempty"`
	TTL                int64  `dynamodbav:"ttl,omitempty"`
}

func toRecord(f *domain.File) record {
	return record{
		FileID: f.FileID, Status: string(f.Status), S3Key: f.S3Key, Filename: f.Filename,
		ContentType: f.ContentType, Size: f.Size, Encrypted: f.Encrypted,
		RequestedExpiresIn: f.RequestedExpiresIn, ExpiresAt: f.ExpiresAt,
		MaxDownloads: f.MaxDownloads, DownloadCount: f.DownloadCount,
		PasswordHash: f.PasswordHash, ManageSecretHash: f.ManageSecretHash,
		NotifyTarget: f.NotifyTarget, CreatedAt: f.CreatedAt,
		GSI1PK: sweepPartition, GSI1SK: f.ExpiresAt,
	}
}

func (r record) toFile() *domain.File {
	return &domain.File{
		FileID: r.FileID, Status: domain.Status(r.Status), S3Key: r.S3Key, Filename: r.Filename,
		ContentType: r.ContentType, Size: r.Size, SHA256: r.SHA256, Encrypted: r.Encrypted,
		RequestedExpiresIn: r.RequestedExpiresIn, ExpiresAt: r.ExpiresAt,
		MaxDownloads: r.MaxDownloads, DownloadCount: r.DownloadCount,
		PasswordHash: r.PasswordHash, FailedAttempts: r.FailedAttempts, LockedUntil: r.LockedUntil,
		ManageSecretHash: r.ManageSecretHash, NotifyTarget: r.NotifyTarget, CreatedAt: r.CreatedAt,
		DeletedAt: r.DeletedAt, DeletedReason: r.DeletedReason,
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

// Activate は AP3 を実装する。
func (s *Files) Activate(ctx context.Context, id string, expiresAt, now int64) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                aws.String(s.table),
		Key:                      key(id),
		UpdateExpression:         aws.String("SET #status = :active, expires_at = :exp, gsi1sk = :exp"),
		ConditionExpression:      aws.String("#status = :pending AND expires_at > :now"),
		ExpressionAttributeNames: map[string]string{"#status": "status"},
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

// ConsumeDownload は AP4 を実装する。状態、期限、回数上限、ロックをすべて同じ条件付き書き込みで
// 検査するので、同時リクエストでも max_downloads を超えない。
func (s *Files) ConsumeDownload(ctx context.Context, id string, now int64) (*domain.File, error) {
	out, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:        aws.String(s.table),
		Key:              key(id),
		UpdateExpression: aws.String("ADD download_count :one"),
		ConditionExpression: aws.String("#status = :active AND expires_at > :now " +
			"AND (attribute_not_exists(max_downloads) OR download_count < max_downloads) " +
			"AND (attribute_not_exists(locked_until) OR locked_until <= :now)"),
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

// RecordPasswordFailure は AP5 を実装する。加算はアトミックで、カウンターが上限以上になったのを
// 観測した側がロックを設定する(二重に設定しても無害)。
func (s *Files) RecordPasswordFailure(ctx context.Context, id string, now, maxAttempts, lockSeconds int64) (int64, int64, error) {
	out, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 aws.String(s.table),
		Key:                       key(id),
		UpdateExpression:          aws.String("ADD failed_attempts :one"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":one": num(1)},
		ReturnValues:              types.ReturnValueAllNew,
	})
	if err != nil {
		return 0, 0, err
	}
	var r record
	if err := attributevalue.UnmarshalMap(out.Attributes, &r); err != nil {
		return 0, 0, err
	}
	if r.FailedAttempts < maxAttempts {
		return r.FailedAttempts, 0, nil
	}
	lockedUntil := now + lockSeconds
	_, err = s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:        aws.String(s.table),
		Key:              key(id),
		UpdateExpression: aws.String("SET locked_until = :until, failed_attempts = :zero"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":until": num(lockedUntil),
			":zero":  num(0),
		},
	})
	if err != nil {
		return 0, 0, err
	}
	return 0, lockedUntil, nil
}

// ResetPasswordFailures は、カウンターとロックを解除する。
func (s *Files) ResetPasswordFailures(ctx context.Context, id string) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 aws.String(s.table),
		Key:                       key(id),
		UpdateExpression:          aws.String("SET failed_attempts = :zero REMOVE locked_until"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":zero": num(0)},
	})
	return err
}

// MarkDeleted は AP7 を実装する。墓標を残し、スパースな掃除用インデックスからアイテムを外し
// (cleanup から見えなくなる)、墓標を消す TTL を設定する。
func (s *Files) MarkDeleted(ctx context.Context, id, reason string, now, ttl int64) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table),
		Key:       key(id),
		UpdateExpression: aws.String("SET #status = :deleted, deleted_at = :now, deleted_reason = :reason, #ttl = :ttl " +
			"REMOVE gsi1pk, gsi1sk"),
		ConditionExpression:      aws.String("attribute_exists(file_id) AND #status <> :deleted"),
		ExpressionAttributeNames: map[string]string{"#status": "status", "#ttl": "ttl"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":deleted": str(string(domain.StatusDeleted)),
			":now":     num(now),
			":reason":  str(reason),
			":ttl":     num(ttl),
		},
	})
	if isConditionFailed(err) {
		return domain.ErrConditionFailed
	}
	return err
}

// ListSweepable は AP6 を実装する。スパースな GSI1 から、期限を過ぎたファイルを読む。
// インデックスは結果整合なので古い結果が返ることがあり、MarkDeleted がそれを防ぐ。
func (s *Files) ListSweepable(ctx context.Context, now int64, limit int) ([]*domain.File, error) {
	var out []*domain.File
	var start map[string]types.AttributeValue
	for len(out) < limit {
		res, err := s.client.Query(ctx, &dynamodb.QueryInput{
			TableName:              aws.String(s.table),
			IndexName:              aws.String("gsi1"),
			KeyConditionExpression: aws.String("gsi1pk = :p AND gsi1sk <= :now"),
			ExpressionAttributeValues: map[string]types.AttributeValue{
				":p":   str(sweepPartition),
				":now": num(now),
			},
			Limit:             aws.Int32(int32(limit - len(out))),
			ExclusiveStartKey: start,
		})
		if err != nil {
			return nil, err
		}
		for _, item := range res.Items {
			var r record
			if err := attributevalue.UnmarshalMap(item, &r); err != nil {
				return nil, err
			}
			out = append(out, r.toFile())
		}
		if res.LastEvaluatedKey == nil {
			break
		}
		start = res.LastEvaluatedKey
	}
	return out, nil
}

// SetSHA256 は、ファイルが削除済みでなければ内容のハッシュを記録する。
func (s *Files) SetSHA256(ctx context.Context, id, sum string) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 aws.String(s.table),
		Key:                       key(id),
		UpdateExpression:          aws.String("SET sha256 = :sum"),
		ConditionExpression:       aws.String("attribute_exists(file_id) AND #status <> :deleted"),
		ExpressionAttributeNames:  map[string]string{"#status": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":sum": str(sum), ":deleted": str(string(domain.StatusDeleted))},
	})
	if isConditionFailed(err) {
		return domain.ErrConditionFailed
	}
	return err
}
