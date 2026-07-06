package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/client"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/config"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/database"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/jobs"
	localnats "git.xsenth.com/neosenth/vihi-localization-service/internal/nats"
	googleprovider "git.xsenth.com/neosenth/vihi-localization-service/internal/provider/google"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/repository"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/service"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/storage"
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

	translateClient, err := googleprovider.NewTranslateClient(ctx, cfg.Google)
	if err != nil {
		log.Fatalf("create translation client: %v", err)
	}
	defer translateClient.Close()

	speechClient, err := googleprovider.NewSpeechClient(ctx, cfg.Google)
	if err != nil {
		log.Fatalf("create speech client: %v", err)
	}
	defer speechClient.Close()

	mediaStorage, err := storage.NewMediaStorage(ctx, cfg.S3, cfg.Google)
	if err != nil {
		log.Fatalf("create media storage: %v", err)
	}
	defer mediaStorage.Close()

	textRepo := repository.NewTextRepository(db)
	subRepo := repository.NewSubtitleRepository(db)
	localizationSvc := service.NewLocalizationService(cfg.Localization, textRepo, subRepo, translateClient, translateClient)
	videoClient := client.NewVideoClient(cfg.VideoService.URL, cfg.VideoService.Timeout, cfg.Service.Name)
	subtitleSvc := service.NewSubtitleService(cfg.Localization, subRepo, translateClient, speechClient, mediaStorage, videoClient)

	consumer, err := localnats.NewConsumer(cfg.NATS)
	if err != nil {
		log.Fatalf("create nats consumer: %v", err)
	}
	defer consumer.Close()

	textProcessor := jobs.NewTextProcessor(localizationSvc)
	subtitleProcessor := jobs.NewSubtitleProcessor(subtitleSvc)
	accountDeletionProcessor := jobs.NewAccountDeletionProcessor(db, mediaStorage, consumer, cfg.NATS.UserEventSubject)

	var wg sync.WaitGroup
	run := func(name, subject, durable string, fn localnats.MessageHandler) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := consumer.Run(ctx, subject, durable, fn); err != nil {
				log.Printf("%s consumer stopped with error: %v", name, err)
				stop()
			}
		}()
	}
	run("text-upsert", cfg.NATS.TextUpsertSubject, "text-upsert", textProcessor.HandleUpsert)
	run("text-delete", cfg.NATS.TextDeleteSubject, "text-delete", textProcessor.HandleDelete)
	run("subtitle-request", cfg.NATS.SubtitleRequestSubject, "subtitle-request", subtitleProcessor.HandleRequest)
	run("account-deletion", cfg.NATS.UserEventSubject, "account-deletion", accountDeletionProcessor.Handle)

	log.Println("localization worker started")
	<-ctx.Done()
	wg.Wait()
	log.Println("localization worker stopped")
}
