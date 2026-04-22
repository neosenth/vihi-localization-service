package storage

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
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

func (s *MediaStorage) StageS3ObjectAudioToGCS(ctx context.Context, sourceBucket, sourceKey, destKey string) (string, error) {
	sourceBucket, sourceKey, destKey, err := s.validateStageRequest(sourceBucket, sourceKey, destKey)
	if err != nil {
		return "", err
	}
	inputPath, err := s.downloadS3ObjectToTemp(ctx, sourceBucket, sourceKey)
	if err != nil {
		return "", err
	}
	defer os.Remove(inputPath)

	outputFile, err := os.CreateTemp("", "vihi-subtitle-audio-*.flac")
	if err != nil {
		return "", fmt.Errorf("create subtitle audio temp file: %w", err)
	}
	outputPath := outputFile.Name()
	_ = outputFile.Close()
	defer os.Remove(outputPath)

	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx,
		"ffmpeg",
		"-y",
		"-hide_banner",
		"-loglevel", "error",
		"-i", inputPath,
		"-vn",
		"-ac", "1",
		"-ar", "16000",
		"-f", "flac",
		outputPath,
	)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("extract subtitle audio: %w: %s", err, truncate(strings.TrimSpace(stderr.String()), 1000))
	}

	f, err := os.Open(outputPath)
	if err != nil {
		return "", fmt.Errorf("open subtitle audio temp file: %w", err)
	}
	defer f.Close()
	if err := s.uploadGCSObject(ctx, destKey, "audio/flac", f); err != nil {
		return "", err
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
	if sourceBucket != strings.TrimSpace(s.cfg.MediaBucket) && sourceBucket != strings.TrimSpace(s.cfg.VideoInputBucket) {
		return "", "", "", fmt.Errorf("source bucket is not allowed")
	}
	return sourceBucket, sourceKey, filepath.ToSlash(destKey), nil
}

func (s *MediaStorage) downloadS3ObjectToTemp(ctx context.Context, sourceBucket, sourceKey string) (string, error) {
	obj, err := s.s3Client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(sourceBucket), Key: aws.String(sourceKey)})
	if err != nil {
		return "", fmt.Errorf("get source media from s3: %w", err)
	}
	defer obj.Body.Close()

	f, err := os.CreateTemp("", "vihi-subtitle-source-*")
	if err != nil {
		return "", fmt.Errorf("create subtitle source temp file: %w", err)
	}
	path := f.Name()
	if _, err := io.Copy(f, obj.Body); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("write subtitle source temp file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("close subtitle source temp file: %w", err)
	}
	return path, nil
}

func (s *MediaStorage) uploadGCSObject(ctx context.Context, key, contentType string, body io.Reader) error {
	w := s.gcsClient.Bucket(s.gcsStaging).Object(key).NewWriter(ctx)
	w.ContentType = contentType
	if _, err := io.Copy(w, body); err != nil {
		_ = w.Close()
		return fmt.Errorf("copy subtitle audio to gcs: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("close gcs writer: %w", err)
	}
	return nil
}

func truncate(value string, maxLen int) string {
	if maxLen <= 0 || len(value) <= maxLen {
		return value
	}
	return value[:maxLen] + "..."
}
