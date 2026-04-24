package client

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	videov1 "git.xsenth.com/neosenth/vihi-gen-go/video/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/video/v1/videov1connect"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/models"
)

type VideoClient struct {
	client      videov1connect.InternalVideoServiceClient
	serviceName string
}

func NewVideoClient(baseURL string, timeout time.Duration, serviceName string) *VideoClient {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return nil
	}
	serviceName = strings.TrimSpace(serviceName)
	if serviceName == "" {
		serviceName = "localization-service"
	}
	httpClient := &http.Client{Timeout: timeout}
	return &VideoClient{
		client:      videov1connect.NewInternalVideoServiceClient(httpClient, baseURL, connect.WithGRPC()),
		serviceName: serviceName,
	}
}

func (c *VideoClient) RegisterCaptionTrack(ctx context.Context, track models.SubtitleTrack) error {
	if c == nil || c.client == nil {
		return nil
	}
	req := connect.NewRequest(&videov1.RegisterCaptionTrackRequest{
		VideoId:    track.VideoID,
		Locale:     track.Locale,
		IsSource:   track.IsSource,
		FileFormat: track.FileFormat,
		S3Bucket:   track.StorageBucket,
		S3Key:      track.StorageKey,
		Status:     track.Status,
	})
	req.Header().Set("X-Service-Name", c.serviceName)
	_, err := c.client.RegisterCaptionTrack(ctx, req)
	if err != nil {
		return fmt.Errorf("register caption track with video-service: %w", err)
	}
	return nil
}
