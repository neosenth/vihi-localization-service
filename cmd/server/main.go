package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/grpcreflect"
	"git.xsenth.com/neosenth/vihi-gen-go/localization/v1/localizationv1connect"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/config"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/database"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/handler"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/middleware"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/repository"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/service"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := database.Connect(ctx, cfg.Database)
	if err != nil {
		log.Fatalf("connect database: %v", err)
	}
	defer db.Close()

	textRepo := repository.NewTextRepository(db)
	subRepo := repository.NewSubtitleRepository(db)
	localizationSvc := service.NewLocalizationService(cfg.Localization, textRepo, subRepo, nil, nil)
	subtitleSvc := service.NewSubtitleService(cfg.Localization, subRepo, nil, nil, nil, nil)
	h := handler.NewHandler(localizationSvc, subtitleSvc)

	mux := http.NewServeMux()
	path, handlerFn := localizationv1connect.NewLocalizationServiceHandler(
		h,
		connect.WithInterceptors(middleware.NewAuthInterceptor(cfg)),
	)
	mux.Handle(path, handlerFn)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("/ready", func(w http.ResponseWriter, r *http.Request) {
		if err := db.PingContext(r.Context()); err != nil {
			http.Error(w, "database not ready", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ready"))
	})
	if cfg.Service.EnableReflection {
		reflector := grpcreflect.NewStaticReflector(localizationv1connect.LocalizationServiceName)
		mux.Handle(grpcreflect.NewHandlerV1(reflector))
		mux.Handle(grpcreflect.NewHandlerV1Alpha(reflector))
	}

	server := &http.Server{
		Addr:         config.Addr(cfg.Service.Host, cfg.Service.Port),
		Handler:      mux,
		ReadTimeout:  cfg.Service.ReadTimeout,
		WriteTimeout: cfg.Service.WriteTimeout,
	}

	go func() {
		log.Printf("localization server listening on %s", server.Addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Service.ShutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown error: %v", err)
	}
	fmt.Println("localization server stopped")
	time.Sleep(50 * time.Millisecond)
}
