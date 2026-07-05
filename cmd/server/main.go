// Command server is the single localization process. Depending on TARGET it
// runs the Connect HTTP API server, the NATS worker consumers, or (the
// default) both in one process:
//
//	TARGET unset/"" or "all"        -> server + worker
//	TARGET "server"                 -> server only
//	TARGET "worker"                 -> worker only
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/grpcreflect"
	"git.xsenth.com/neosenth/vihi-gen-go/localization/v1/localizationv1connect"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/app"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/client"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/config"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/database"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/handler"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/jobs"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/middleware"
	localnats "git.xsenth.com/neosenth/vihi-localization-service/internal/nats"
	googleprovider "git.xsenth.com/neosenth/vihi-localization-service/internal/provider/google"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/repository"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/service"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/storage"
	"github.com/jmoiron/sqlx"
)

func main() {
	os.Exit(run())
}

// run is main's body; it returns the process exit code so deferred cleanup
// (closeWorker, db.Close) always executes before os.Exit.
func run() int {
	mode, err := app.ResolveMode(os.Getenv("TARGET"))
	if err != nil {
		log.Printf("resolve run mode: %v", err)
		return 1
	}

	cfg, err := config.Load()
	if err != nil {
		log.Printf("load config: %v", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := database.Connect(ctx, cfg.Database)
	if err != nil {
		log.Printf("connect database: %v", err)
		return 1
	}
	defer db.Close()

	textRepo := repository.NewTextRepository(db)
	subRepo := repository.NewSubtitleRepository(db)

	// fatal receives unrecoverable asynchronous failures (consumer loop death,
	// HTTP listener failure). The first one triggers the shared shutdown path
	// (cancel ctx, drain HTTP, bounded wg.Wait) and a non-zero exit so the pod
	// restarts with crashloop backoff — in every mode.
	fatal := make(chan error, 8)

	var wg sync.WaitGroup
	if mode.RunsWorker() {
		closeWorker, err := startWorker(ctx, cfg, db, textRepo, subRepo, &wg, fatal)
		if err != nil {
			// Fatal in every mode: a merged pod must not degrade to
			// server-only when its worker lane cannot start.
			log.Printf("start worker: %v", err)
			return 1
		}
		defer closeWorker()
	}

	var server *http.Server
	if mode.RunsServer() {
		server = newHTTPServer(cfg, db, textRepo, subRepo)
		go func() {
			log.Printf("localization server listening on %s (mode=%s)", server.Addr, mode)
			if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				// Report back to main instead of log.Fatalf so deferred
				// cleanup (closeWorker, db.Close) runs before exiting.
				reportFatal(fatal, fmt.Errorf("http server: %w", err))
			}
		}()
	} else {
		log.Printf("localization worker started (mode=%s)", mode)
	}

	exitCode := 0
	select {
	case <-ctx.Done():
	case err := <-fatal:
		log.Printf("fatal: %v; shutting down", err)
		exitCode = 1
		stop() // cancel the shared ctx so the remaining consumer loops drain
	}
	if server != nil {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Service.ShutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("shutdown error: %v", err)
		}
	}
	// Consumers observe the cancelled signal context and drain; wait (bounded)
	// for in-flight messages to finish before closing shared resources.
	if !waitGroupWithTimeout(&wg, cfg.Service.ShutdownTimeout) {
		log.Printf("consumer drain timed out after %s; continuing shutdown (unacked messages will be redelivered)", cfg.Service.ShutdownTimeout)
	}
	log.Printf("localization process stopped (mode=%s, exit=%d)", mode, exitCode)
	time.Sleep(50 * time.Millisecond)
	return exitCode
}

// reportFatal delivers err to the fatal channel without ever blocking; only
// the first error matters, later ones are dropped (shutdown is already in
// progress by then).
func reportFatal(fatal chan<- error, err error) {
	select {
	case fatal <- err:
	default:
	}
}

// waitGroupWithTimeout waits for wg up to timeout; it reports whether the
// wait completed in time.
func waitGroupWithTimeout(wg *sync.WaitGroup, timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}

// newHTTPServer builds the Connect API server exactly as the standalone
// server binary always has (request-path services do not need the Google
// clients, so they are wired with nil providers).
func newHTTPServer(cfg *config.Config, db *sqlx.DB, textRepo *repository.TextRepository, subRepo *repository.SubtitleRepository) *http.Server {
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

	return &http.Server{
		Addr:         config.Addr(cfg.Service.Host, cfg.Service.Port),
		Handler:      mux,
		ReadTimeout:  cfg.Service.ReadTimeout,
		WriteTimeout: cfg.Service.WriteTimeout,
	}
}

// startWorker wires the worker dependencies (Google clients, media storage,
// video client, NATS consumer) and launches the consumer loops on the shared
// signal context. It returns a cleanup func that must run after the loops
// have drained (bounded wg.Wait). Durable names and subjects are unchanged
// from the standalone worker binary.
//
// A consumer loop that stops with an error is fatal in every mode: the error
// is reported on the fatal channel and main runs the shared shutdown path,
// exiting non-zero so the pod restarts.
func startWorker(
	ctx context.Context,
	cfg *config.Config,
	db *sqlx.DB,
	textRepo *repository.TextRepository,
	subRepo *repository.SubtitleRepository,
	wg *sync.WaitGroup,
	fatal chan<- error,
) (cleanup func(), err error) {
	var closers []func()
	closeAll := func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i]()
		}
	}
	defer func() {
		if err != nil {
			closeAll()
		}
	}()

	translateClient, err := googleprovider.NewTranslateClient(ctx, cfg.Google)
	if err != nil {
		return nil, err
	}
	closers = append(closers, func() { translateClient.Close() })

	speechClient, err := googleprovider.NewSpeechClient(ctx, cfg.Google)
	if err != nil {
		return nil, err
	}
	closers = append(closers, func() { speechClient.Close() })

	mediaStorage, err := storage.NewMediaStorage(ctx, cfg.S3, cfg.Google)
	if err != nil {
		return nil, err
	}
	closers = append(closers, func() { mediaStorage.Close() })

	consumer, err := localnats.NewConsumer(cfg.NATS)
	if err != nil {
		return nil, err
	}
	closers = append(closers, consumer.Close)

	localizationSvc := service.NewLocalizationService(cfg.Localization, textRepo, subRepo, translateClient, translateClient)
	videoClient := client.NewVideoClient(cfg.VideoService.URL, cfg.VideoService.Timeout, cfg.Service.Name)
	subtitleSvc := service.NewSubtitleService(cfg.Localization, subRepo, translateClient, speechClient, mediaStorage, videoClient)

	textProcessor := jobs.NewTextProcessor(localizationSvc)
	subtitleProcessor := jobs.NewSubtitleProcessor(subtitleSvc)
	accountDeletionProcessor := jobs.NewAccountDeletionProcessor(db, mediaStorage, consumer, cfg.NATS.UserEventSubject)

	run := func(name, subject, durable string, fn localnats.MessageHandler) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := consumer.Run(ctx, subject, durable, fn); err != nil {
				// A dead consumer lane must take the process down (non-zero)
				// in every mode; main drains and exits so the pod restarts.
				reportFatal(fatal, fmt.Errorf("%s consumer stopped: %w", name, err))
			}
		}()
	}
	run("text-upsert", cfg.NATS.TextUpsertSubject, "text-upsert", textProcessor.HandleUpsert)
	run("text-delete", cfg.NATS.TextDeleteSubject, "text-delete", textProcessor.HandleDelete)
	run("subtitle-request", cfg.NATS.SubtitleRequestSubject, "subtitle-request", subtitleProcessor.HandleRequest)
	run("account-deletion", cfg.NATS.UserEventSubject, "account-deletion", accountDeletionProcessor.Handle)

	log.Println("localization worker consumers started")
	return closeAll, nil
}
