# vihi-localization-service

ConnectRPC service for ViHi localization: translations and subtitles.

## Responsibilities

- serve localized strings for the consumer app and web properties (`localization.v1.LocalizationService`)
- manage subtitle content, including video-linked subtitles via the video-service client
- background jobs for localization data processing

## Stack

- Go, ConnectRPC (protobuf contracts from `vihi-proto-registry`)
- PostgreSQL
- Deployed as part of the ViHi platform composition (see `vihi-platform`)

## Local Run

1. Copy env and fill secrets: `cp env.example .env`
2. Start service: `make run`