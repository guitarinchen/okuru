package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"okuru/backend/internal/domain"
)

// eventRecord は、domain.Event の DynamoDB 上の表現。
type eventRecord struct {
	FileID    string            `dynamodbav:"file_id"`
	SK        string            `dynamodbav:"sk"`
	Type      string            `dynamodbav:"type"`
	IPHash    string            `dynamodbav:"ip_hash,omitempty"`
	UserAgent string            `dynamodbav:"user_agent,omitempty"`
	Detail    map[string]string `dynamodbav:"detail,omitempty"`
	TTL       int64             `dynamodbav:"ttl,omitempty"`
}

// Events は、events テーブル上で domain.EventStore を実装する。
type Events struct {
	client *dynamodb.Client
	table  string
}

func NewEvents(client *dynamodb.Client, table string) *Events {
	return &Events{client: client, table: table}
}

var _ domain.EventStore = (*Events)(nil)

// eventSK は、時刻順に並ぶソートキーを作る。ゼロ埋めしたエポックミリ秒に乱数の接尾辞を付け、
// 同じミリ秒の 2 つのイベントが衝突しないようにする。
func eventSK(at time.Time) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%013d#%s", at.UnixMilli(), hex.EncodeToString(b))
}

func parseEventTime(sk string) time.Time {
	var ms int64
	_, _ = fmt.Sscanf(sk, "%d#", &ms)
	return time.UnixMilli(ms).UTC()
}

func (s *Events) Put(ctx context.Context, e *domain.Event) error {
	item, err := attributevalue.MarshalMap(eventRecord{
		FileID: e.FileID, SK: eventSK(e.At), Type: string(e.Type),
		IPHash: e.IPHash, UserAgent: e.UserAgent, Detail: e.Detail, TTL: e.TTL,
	})
	if err != nil {
		return err
	}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item})
	return err
}

// List は AP8 を実装する。新しい順。
func (s *Events) List(ctx context.Context, fileID string, limit int) ([]domain.Event, error) {
	out, err := s.client.Query(ctx, &dynamodb.QueryInput{
		TableName:                 aws.String(s.table),
		KeyConditionExpression:    aws.String("file_id = :id"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":id": str(fileID)},
		ScanIndexForward:          aws.Bool(false),
		Limit:                     aws.Int32(int32(limit)),
		ConsistentRead:            aws.Bool(true),
	})
	if err != nil {
		return nil, err
	}
	events := make([]domain.Event, 0, len(out.Items))
	for _, item := range out.Items {
		var r eventRecord
		if err := attributevalue.UnmarshalMap(item, &r); err != nil {
			return nil, err
		}
		events = append(events, domain.Event{
			FileID: r.FileID, Type: domain.EventType(r.Type), At: parseEventTime(r.SK),
			IPHash: r.IPHash, UserAgent: r.UserAgent, Detail: r.Detail, TTL: r.TTL,
		})
	}
	return events, nil
}
