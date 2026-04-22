package handler

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	localizationv1 "git.xsenth.com/neosenth/vihi-gen-go/localization/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/localization/v1/localizationv1connect"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/models"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/service"
	"github.com/google/uuid"
)

type Handler struct {
	svc       *service.LocalizationService
	subtitles *service.SubtitleService
}

func NewHandler(svc *service.LocalizationService, subtitles *service.SubtitleService) *Handler {
	return &Handler{svc: svc, subtitles: subtitles}
}

var _ localizationv1connect.LocalizationServiceHandler = (*Handler)(nil)

func (h *Handler) UpsertTextResource(ctx context.Context, req *connect.Request[localizationv1.UpsertTextResourceRequest]) (*connect.Response[localizationv1.UpsertTextResourceResponse], error) {
	key := req.Msg.GetKey()
	resource, err := h.svc.UpsertTextResource(ctx, models.TextUpsertEvent{
		TextResourceKey: models.TextResourceKey{
			ResourceType: key.GetResourceType(),
			ResourceID:   key.GetResourceId(),
			FieldName:    key.GetFieldName(),
		},
		OwnerService: req.Msg.GetOwnerService(),
		SourceLocale: req.Msg.GetSourceLocale(),
		SourceText:   req.Msg.GetSourceText(),
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	return connect.NewResponse(&localizationv1.UpsertTextResourceResponse{
		Key:            protoKey(models.TextResourceKey{ResourceType: resource.ResourceType, ResourceID: resource.ResourceID, FieldName: resource.FieldName}),
		SourceLocale:   resource.SourceLocale,
		SourceTextHash: resource.SourceTextHash,
		Status:         resource.Status,
	}), nil
}

func (h *Handler) DeleteTextResource(ctx context.Context, req *connect.Request[localizationv1.DeleteTextResourceRequest]) (*connect.Response[localizationv1.DeleteTextResourceResponse], error) {
	key := req.Msg.GetKey()
	err := h.svc.DeleteTextResource(ctx, models.TextResourceKey{
		ResourceType: key.GetResourceType(),
		ResourceID:   key.GetResourceId(),
		FieldName:    key.GetFieldName(),
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&localizationv1.DeleteTextResourceResponse{Success: true}), nil
}

func (h *Handler) ResolveText(ctx context.Context, req *connect.Request[localizationv1.ResolveTextRequest]) (*connect.Response[localizationv1.ResolveTextResponse], error) {
	key := req.Msg.GetKey()
	modelKey := models.TextResourceKey{
		ResourceType: key.GetResourceType(),
		ResourceID:   key.GetResourceId(),
		FieldName:    key.GetFieldName(),
	}
	text, err := h.svc.ResolveText(ctx, modelKey, req.Msg.GetLocaleContext().GetLocale())
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	return connect.NewResponse(&localizationv1.ResolveTextResponse{Key: protoKey(modelKey), Text: text}), nil
}

func (h *Handler) BatchResolveText(ctx context.Context, req *connect.Request[localizationv1.BatchResolveTextRequest]) (*connect.Response[localizationv1.BatchResolveTextResponse], error) {
	keys := make([]models.TextResourceKey, 0, len(req.Msg.GetItems()))
	for _, item := range req.Msg.GetItems() {
		key := item.GetKey()
		keys = append(keys, models.TextResourceKey{
			ResourceType: key.GetResourceType(),
			ResourceID:   key.GetResourceId(),
			FieldName:    key.GetFieldName(),
		})
	}
	items, err := h.svc.BatchResolveText(ctx, keys, req.Msg.GetLocaleContext().GetLocale())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&localizationv1.BatchResolveTextResponse{Items: items}), nil
}

func (h *Handler) RequestSubtitleJob(ctx context.Context, req *connect.Request[localizationv1.RequestSubtitleJobRequest]) (*connect.Response[localizationv1.RequestSubtitleJobResponse], error) {
	if h.subtitles == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errSubtitleServiceUnavailable)
	}
	job, err := h.subtitles.RequestJob(ctx, models.SubtitleRequestEvent{
		VideoID:          req.Msg.GetVideoId(),
		UserID:           req.Msg.GetUserId(),
		SourceBucket:     req.Msg.GetSourceBucket(),
		SourceKey:        req.Msg.GetSourceKey(),
		RequestedLocales: req.Msg.GetRequestedLocales(),
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	return connect.NewResponse(&localizationv1.RequestSubtitleJobResponse{
		JobId:  job.ID.String(),
		Status: job.Status,
	}), nil
}

func (h *Handler) GetSubtitleJob(ctx context.Context, req *connect.Request[localizationv1.GetSubtitleJobRequest]) (*connect.Response[localizationv1.GetSubtitleJobResponse], error) {
	if h.subtitles == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errSubtitleServiceUnavailable)
	}
	jobID, err := uuid.Parse(req.Msg.GetJobId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	job, tracks, err := h.subtitles.GetJob(ctx, jobID)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	resp := &localizationv1.GetSubtitleJobResponse{
		JobId:         job.ID.String(),
		VideoId:       job.VideoID,
		SourceLocale:  job.DetectedLocale,
		Status:        job.Status,
		FailureReason: stringValue(job.FailureReason),
		Tracks:        make([]*localizationv1.SubtitleTrackStatus, 0, len(tracks)),
	}
	for _, track := range tracks {
		resp.Tracks = append(resp.Tracks, &localizationv1.SubtitleTrackStatus{
			Locale:   track.Locale,
			IsSource: track.IsSource,
			Status:   track.Status,
			Url:      track.PublicURL,
		})
	}
	return connect.NewResponse(resp), nil
}

func protoKey(key models.TextResourceKey) *localizationv1.TextResourceKey {
	return &localizationv1.TextResourceKey{
		ResourceType: key.ResourceType,
		ResourceId:   key.ResourceID,
		FieldName:    key.FieldName,
	}
}

var errSubtitleServiceUnavailable = errors.New("subtitle service is unavailable")

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
