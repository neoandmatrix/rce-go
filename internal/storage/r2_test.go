package storage

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type fakeS3 struct {
	put    *s3.PutObjectInput
	get    *s3.GetObjectInput
	delete *s3.DeleteObjectInput
}

func (f *fakeS3) PutObject(ctx context.Context, input *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.put = input
	return &s3.PutObjectOutput{}, nil
}
func (f *fakeS3) GetObject(ctx context.Context, input *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	f.get = input
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewBufferString("data"))}, nil
}
func (f *fakeS3) DeleteObject(ctx context.Context, input *s3.DeleteObjectInput, _ ...func(*s3.Options)) (*s3.DeleteObjectOutput, error) {
	f.delete = input
	return &s3.DeleteObjectOutput{}, nil
}

func TestR2StoreBuildsPrivateObjectRequests(t *testing.T) {
	client := &fakeS3{}
	store := &R2Store{client: client, bucket: "judge"}
	if err := store.Put(context.Background(), "tests/p/t.in", bytes.NewBufferString("abc"), 3, "hash"); err != nil {
		t.Fatal(err)
	}
	if aws.ToString(client.put.Bucket) != "judge" || aws.ToString(client.put.Key) != "tests/p/t.in" {
		t.Fatalf("unexpected PutObject input: %+v", client.put)
	}
	if client.put.Metadata["sha256"] != "hash" || aws.ToInt64(client.put.ContentLength) != 3 {
		t.Fatalf("missing object integrity metadata: %+v", client.put)
	}
	if _, err := store.Get(context.Background(), "../escape"); err == nil {
		t.Fatal("expected invalid key rejection")
	}
}

func TestValidateR2Config(t *testing.T) {
	valid := R2Config{Endpoint: "https://account.r2.cloudflarestorage.com", Region: "auto", AccessKeyID: "id", SecretAccessKey: "secret", Bucket: "bucket"}
	if err := validateR2Config(valid); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	valid.Endpoint = "not-a-url"
	if err := validateR2Config(valid); err == nil {
		t.Fatal("expected invalid endpoint rejection")
	}
}
