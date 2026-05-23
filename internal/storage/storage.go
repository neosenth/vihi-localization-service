package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"cloud.google.com/go/storage"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/config"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type MediaStorage struct {
	s3Client   *s3.Client
	gcsClient  *storage.Client
	cfg        config.S3Config
	gcsStaging string
}

func NewMediaStorage(ctx context.Context, s3cfg config.S3Config, googleCfg config.GoogleConfig) (*MediaStorage, error) {
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion(s3cfg.Region),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(s3cfg.AccessKeyID, s3cfg.SecretAccessKey, "")),
	)
	if err != nil {
		return nil, fmt.Errorf("load aws config: %w", err)
	}
	s3Client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		if strings.TrimSpace(s3cfg.Endpoint) != "" {
			o.BaseEndpoint = aws.String(s3cfg.Endpoint)
		}
		o.UsePathStyle = s3cfg.UsePathStyle
	})
	gcsClient, err := storage.NewClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("create gcs client: %w", err)
	}
	return &MediaStorage{s3Client: s3Client, gcsClient: gcsClient, cfg: s3cfg, gcsStaging: googleCfg.SpeechStagingBucket}, nil
}

func (s *MediaStorage) Close() error {
	if s == nil || s.gcsClient == nil {
		return nil
	}
	return s.gcsClient.Close()
}

func (s *MediaStorage) StageS3ObjectToGCS(ctx context.Context, sourceBucket, sourceKey, destKey string) (string, error) {
	sourceBucket, sourceKey, destKey, err := s.validateStageRequest(sourceBucket, sourceKey, destKey)
	if err != nil {
		return "", err
	}
	obj, err := s.s3Client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(sourceBucket), Key: aws.String(sourceKey)})
	if err != nil {
		return "", fmt.Errorf("get source media from s3: %w", err)
	}
	defer obj.Body.Close()
	w := s.gcsClient.Bucket(s.gcsStaging).Object(destKey).NewWriter(ctx)
	w.ContentType = aws.ToString(obj.ContentType)
	if _, err := io.Copy(w, obj.Body); err != nil {
		_ = w.Close()
		return "", fmt.Errorf("copy source media to gcs: %w", err)
	}
	if err := w.Close(); err != nil {
		return "", fmt.Errorf("close gcs writer: %w", err)
	}
	return fmt.Sprintf("gs://%s/%s", s.gcsStaging, destKey), nil
}

func (s *MediaStorage) UploadCaption(ctx context.Context, userID, videoID, locale string, body []byte) (bucket, key, publicURL string, err error) {
	if s.cfg.MediaBucket == "" {
		return "", "", "", fmt.Errorf("S3_MEDIA_BUCKET is required")
	}
	key = fmt.Sprintf("videos/%s/%s/captions/%s.vtt", userID, videoID, locale)
	_, err = s.s3Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(s.cfg.MediaBucket),
		Key:         aws.String(key),
		Body:        bytes.NewReader(body),
		ContentType: aws.String("text/vtt; charset=utf-8"),
	})
	if err != nil {
		return "", "", "", fmt.Errorf("upload caption vtt: %w", err)
	}
	if s.cfg.MediaCDNDomain != "" {
		publicURL = "https://" + strings.TrimSuffix(strings.TrimPrefix(s.cfg.MediaCDNDomain, "https://"), "/") + "/" + key
	} else {
		publicURL = fmt.Sprintf("https://%s.s3.amazonaws.com/%s", s.cfg.MediaBucket, key)
	}
	return s.cfg.MediaBucket, key, publicURL, nil
}

func (s *MediaStorage) DeleteObject(ctx context.Context, bucket, key string) error {
	bucket = strings.TrimSpace(bucket)
	key = strings.TrimSpace(key)
	if bucket == "" || key == "" {
		return nil
	}
	_, err := s.s3Client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return fmt.Errorf("delete media object: %w", err)
	}
	return nil
}

func (s *MediaStorage) DeleteGCSObject(ctx context.Context, key string) error {
	key = strings.TrimSpace(key)
	if s == nil || s.gcsClient == nil || strings.TrimSpace(s.gcsStaging) == "" || key == "" {
		return nil
	}
	if err := s.gcsClient.Bucket(s.gcsStaging).Object(key).Delete(ctx); err != nil {
		if errors.Is(err, storage.ErrObjectNotExist) {
			return nil
		}
		return fmt.Errorf("delete gcs staging object: %w", err)
	}
	return nil
}

func (s *MediaStorage) validateStageRequest(sourceBucket, sourceKey, destKey string) (string, string, string, error) {
	if s.gcsStaging == "" {
		return "", "", "", fmt.Errorf("gcs staging bucket is required")
	}
	sourceBucket = strings.TrimSpace(sourceBucket)
	sourceKey = strings.TrimSpace(sourceKey)
	destKey = strings.TrimSpace(destKey)
	if sourceBucket == "" || sourceKey == "" || destKey == "" {
		return "", "", "", fmt.Errorf("source bucket, source key, and destination key are required")
	}
	if sourceBucket != strings.TrimSpace(s.cfg.MediaBucket) {
		return "", "", "", fmt.Errorf("source bucket must be the media bucket")
	}
	return sourceBucket, sourceKey, filepath.ToSlash(destKey), nil
}
