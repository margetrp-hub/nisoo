FROM --platform=$BUILDPLATFORM node:24-alpine AS webui

WORKDIR /src
COPY go/webui/package.json go/webui/package-lock.json ./
COPY go/webui/vendor ./vendor/
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY go/webui/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS source

ARG GOPROXY=https://proxy.golang.org,direct
ARG BUILD_GOMAXPROCS=
ARG BUILD_GOMEMLIMIT=2GiB
ENV GOPROXY=${GOPROXY}
ENV GOGC=100 \
	GOMEMLIMIT=${BUILD_GOMEMLIMIT} \
	GOMAXPROCS=${BUILD_GOMAXPROCS}

WORKDIR /src
COPY runner/ /runner/
COPY go/go.mod go/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod /usr/local/go/bin/go mod download
COPY go/ ./
COPY examples/ /examples/
COPY --from=webui /src/dist ./webui/dist

FROM source AS verify
COPY VERSION LICENSE CONTENT_LICENSE.md NOTICE README.md README.en.md CONTRIBUTING.md SECURITY.md CHANGELOG.md CURRENT_RELEASE.md SYSTEM_GUIDE.md /
COPY docs/NAMING.md /docs/NAMING.md
COPY mobile/package.json /mobile/package.json
COPY desktop-tauri/src-tauri/Cargo.toml desktop-tauri/src-tauri/tauri.conf.json /desktop-tauri/src-tauri/
COPY go/ /go/
COPY media-check/server.py /media-check/server.py
COPY compose.production.yml /compose.production.yml
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    --mount=type=tmpfs,target=/tmp \
    /usr/local/go/bin/go test -timeout 20m ./... \
    && /usr/local/go/bin/go vet ./...

FROM source AS build
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    --mount=type=tmpfs,target=/tmp \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} /usr/local/go/bin/go build -trimpath -ldflags="-s -w" -o /out/root/app/erdai-agent . \
    && mkdir -p /out/root/app/data/media /out/root/etc/ssl/certs \
    && cp /etc/ssl/certs/ca-certificates.crt /out/root/etc/ssl/certs/ca-certificates.crt \
    && ln -s /app/data/media /out/root/erdai-media \
    && chown -R 1000:1000 /out/root/app

FROM source AS verify-race
RUN apk add --no-cache gcc musl-dev
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    --mount=type=tmpfs,target=/tmp \
    CGO_ENABLED=1 /usr/local/go/bin/go test -race -timeout 20m \
    -run 'Test(Hardening|Optimization|Repair|Points|TaskIntent|TaskModel|ModelCheckpoint|ModelStepBudget|PrepareInstanceTaskEndpoint|Doubao|AgentInstance.*Participation|GroupParticipation|ProviderResponse|RuntimeNonDirectKeyword|RuntimeCoalescesBurst|RuntimeKeepsQuietWhenProactive|RuntimeDirectName|GPTImage|VisualPlan|VisualStyle|VisualCapture|VisualPromptAuthority|VisualContinuity|VisualLifestyle|VideoLifestyle|MediaQuality|Dialogue|Memory|NativePrepareSocial|NativePrepareLifestyle|SQLiteQueryCancellation|RuntimeClose|RuntimeFixture|AdminLoginRateLimiting|WebchatCannotSpoof|OpenAIGatewayLeastPrivilege|AdminHighRiskTools|SSRFCustomDialer|QQOfficial|StorageRetention|RelationshipMemories|VideoDurableJobs|AppearanceLibrary|ShouldSuppressSilentFailure|NoTokenFailureSuppressed|SinglePeerCandidPhoto|FollowUpOutfitContinuation|BuildConversationTurns|PrivatePersonaPack|NSFWTieredPolicy|V0311|CompanionAvatar|CompanionReminder)' . \
    && CGO_ENABLED=1 /usr/local/go/bin/go test -race -timeout 5m ./internal/sqliteutil

FROM scratch AS final

ARG ERDAI_RELEASE_VERSION=dev
ARG ERDAI_SOURCE_REVISION=unknown

LABEL org.opencontainers.image.title="Nisoo Core" \
      org.opencontainers.image.version="${ERDAI_RELEASE_VERSION}" \
      org.opencontainers.image.revision="${ERDAI_SOURCE_REVISION}" \
      org.opencontainers.image.description="Nisoo pure Go personal partner core with native platform connectors"

COPY --from=build /out/root /

ENV ERDAI_CORE_LISTEN=0.0.0.0:6280 \
    ERDAI_ADMIN_LISTEN=0.0.0.0:6282 \
    ERDAI_CONFIG_DATABASE=/app/data/nisoo.sqlite3 \
	ERDAI_RUNTIME_DATABASE=/app/data/nisoo.sqlite3 \
	ERDAI_MEDIA_DIR=/app/data/media \
	TZ=Asia/Shanghai

USER 1000:1000
WORKDIR /app

EXPOSE 6280 6282
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
  CMD ["/app/erdai-agent", "--health-check"]

ENTRYPOINT ["/app/erdai-agent"]
