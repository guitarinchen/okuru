package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"okuru/backend/internal/domain"
)

// Objects は、S3 上で domain.ObjectStore を実装する。
type Objects struct {
	client  *s3.Client
	presign *s3.PresignClient
	bucket  string
}

func NewObjects(client *s3.Client, bucket string) *Objects {
	return &Objects{client: client, presign: s3.NewPresignClient(client), bucket: bucket}
}

var _ domain.ObjectStore = (*Objects)(nil)

// PresignPut は Content-Length を署名に含め、実 S3 が異なるサイズを拒否するようにする。
// Floci はこれを強制しない(スパイク S4)ため、complete で HeadObject による検証を行う。
func (o *Objects) PresignPut(ctx context.Context, key string, size int64, ttl time.Duration) (string, error) {
	out, err := o.presign.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(o.bucket),
		Key:           aws.String(key),
		ContentLength: aws.Int64(size),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return out.URL, nil
}

// PresignGet は ResponseContentDisposition を署名に含め、ダウンロード時に元のファイル名を復元する(D8)。
func (o *Objects) PresignGet(ctx context.Context, key, filename string, ttl time.Duration) (string, error) {
	out, err := o.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket:                     aws.String(o.bucket),
		Key:                        aws.String(key),
		ResponseContentDisposition: aws.String(contentDisposition(filename)),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return out.URL, nil
}

func (o *Objects) Size(ctx context.Context, key string) (int64, bool, error) {
	out, err := o.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(o.bucket), Key: aws.String(key)})
	if err != nil {
		if isNotFound(err) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return aws.ToInt64(out.ContentLength), true, nil
}

func isNotFound(err error) bool {
	var nf *types.NotFound
	var nsk *types.NoSuchKey
	var apiErr smithy.APIError
	return errors.As(err, &nf) || errors.As(err, &nsk) ||
		(errors.As(err, &apiErr) && (apiErr.ErrorCode() == "NotFound" || apiErr.ErrorCode() == "NoSuchKey"))
}

// SHA256 は、オブジェクトをストリームでハッシュに流すので、メモリ使用量はサイズに依存しない。
func (o *Objects) SHA256(ctx context.Context, key string) (string, bool, error) {
	out, err := o.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(o.bucket), Key: aws.String(key)})
	if err != nil {
		if isNotFound(err) {
			return "", false, nil
		}
		return "", false, err
	}
	defer func() { _ = out.Body.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, out.Body); err != nil {
		return "", false, err
	}
	return hex.EncodeToString(h.Sum(nil)), true, nil
}

func (o *Objects) Delete(ctx context.Context, key string) error {
	_, err := o.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(o.bucket), Key: aws.String(key)})
	return err
}

// contentDisposition は RFC 5987 形式のヘッダー値を作る。名前はパーセントエンコードするので、
// 非 ASCII を含むどんな文字でも安全。
func contentDisposition(name string) string {
	return "attachment; filename*=UTF-8''" + pctEncode(name)
}

func pctEncode(s string) string {
	const hex = "0123456789ABCDEF"
	b := make([]byte, 0, len(s)*3)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' {
			b = append(b, c)
		} else {
			b = append(b, '%', hex[c>>4], hex[c&15])
		}
	}
	return string(b)
}
