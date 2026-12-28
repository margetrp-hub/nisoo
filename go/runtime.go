// Nisoo Core — Author: ohlao

package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"erdai-agent-core/internal/netguard"
	"erdai-agent-core/internal/sqliteutil"
	"erdai-agent-core/internal/swarmguard"
	"erdai-agent-core/internal/workbench"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// isTestRun is set to true in test_config_helpers_test.go init() so production
// files do not need to import "testing" (which pollutes production flag.CommandLine).
var isTestRun bool

type runtimeCredentials struct {
	runtimeToken string
	hasRuntime   bool
	modelAPIKey  string
	hasModel     bool
	grokAPIKey   string
	hasGrok      bool
	imageAPIKey  string
	hasImage     bool
	opsToken     string
	hasOps       bool
}

const (
	maxRuntimeBody       = 1024 * 1024
	defaultSearchBaseURL = "https://www.bing.com/search?format=rss"
	runtimeWorkerCount   = 6
)

var runtimeDBTemplateCache = sqliteutil.NewTemplateSnapshot()

type RuntimeConfig struct {
	DatabasePath                  string
	ConfigDatabasePath            string
	AdminToken                    string
	CentralPointsURL              string
	CentralPointsToken            string
	RuntimeToken                  string
	ModelAPIKey                   string
	GrokAPIKey                    string
	SearchBaseURL                 string
	ImageAPIKey                   string
	OpsToken                      string
	EncryptionKey                 string
	IdentitySecret                string
	MediaDir                      string
	UpdateRepository              string
	UpdateAPIBaseURL              string
	ModelTimeout                  time.Duration
	VideoPollInterval             time.Duration
	VideoPollMaxTransientFailures int
	VideoAsyncHandoffAfter        time.Duration
	HTTPClient                    *http.Client
	SafeMode                      bool
}

type AgentRuntime struct {
	nativeAssistants              nativeAssistantState
	approvalWaitersMu             sync.Mutex
	approvalWaiters               map[string]chan string
	decisionWaitersMu             sync.Mutex
	decisionWaiters               map[string]chan decisionAnswerPayload
	swarmGuardOnce                sync.Once
	swarmGuard                    *swarmguard.Guard
	capabilityCacheMu             sync.RWMutex
	capabilityCache               *capabilityManifestCacheEntry
	capabilityCacheMap            map[string]*capabilityManifestCacheEntry
	safeMode                      bool
	knowledgeChunkSyncMu          sync.Mutex
	knowledgeChunkSyncCache       map[string]string
	db                            *sql.DB
	readDB                        *sql.DB
	ownsReadDB                    bool
	configStore                   *coreConfigStore
	adminToken                    string
	centralPoints                 *centralPointsClient
	runtimeToken                  string
	modelAPIKey                   string
	grokAPIKey                    string
	searchBaseURL                 string
	imageAPIKey                   string
	opsToken                      string
	credUpdateMu                  sync.Mutex
	credOverride                  atomic.Pointer[runtimeCredentials]
	safePublicMu                  sync.Mutex
	safePublicTransport           *http.Transport
	mediaDir                      string
	updateRepository              string
	updateAPIBaseURL              string
	aead                          cipher.AEAD
	identitySecret                []byte
	client                        *http.Client
	memory                        *MemoryGroupStore
	mediaQuota                    *mediaQuotaStore
	wake                          chan struct{}
	deliveryWake                  chan struct{}
	lifecycle                     context.Context
	cancel                        context.CancelFunc
	workers                       sync.WaitGroup
	closeOnce                     sync.Once
	closeErr                      error
	videoPollInterval             time.Duration
	videoPollMaxTransientFailures int
	leaseMu                       sync.Mutex
	participationMu               sync.Mutex
	platformManager               atomic.Pointer[platformConnectorManager]
	localMCP                      *localMCPHub
	videoMu                       sync.Mutex
	companionEvents               *companionEventHub
	eventsHubOnce                 sync.Once
	upstreamAlertMu               sync.Mutex
	upstreamAlertLast             map[string]time.Time
	groupTTSMu                    sync.Mutex
	groupTTSLastAt                map[string]time.Time
	voiceModeMu                   sync.RWMutex
	voiceModeSessions             map[string]time.Time
	avatarTryOnMu                 sync.Mutex
	avatarTryOnCandidates         map[string]avatarTryOnCandidate
	avatarTryOnGenFunc            func(ctx context.Context, personaID, accessory string) ([]byte, string, error)
	companionActivityMu           sync.Mutex
	companionActivities           []companionActivityItem
	stickerMu                     sync.Mutex
	stickerLastAt                 map[string]time.Time
	stickerRecent                 map[string][]recentStickerUse
	fixedReplyMu                  sync.Mutex
	fixedReplyRecent              map[string][]fixedReplyRecord
	liveStateMu                   sync.Mutex
	lastPhotoAnchors              map[string]recentPhotoAnchor
	badPhrasesMu                  sync.Mutex
	recentBadPhrases              map[string][]string
	presetVideoMu                 sync.Mutex
	presetVideoRecent             map[string][]recentStickerUse
	presetPhotoRecent             map[string][]recentStickerUse
	presetSongMu                  sync.Mutex
	presetSongRecent              map[string][]recentStickerUse
	opsCacheMu                    sync.Mutex
	opsCache                      opsGroupsCacheEntry
	radarCacheMu                  sync.Mutex
	radarCaches                   map[string]radarCacheEntry
	liveBenchRel                  liveBenchReleaseCache
	videoCancelID                 uint64
	videoCancels                  map[uint64]context.CancelFunc
	personaVecMu                  sync.RWMutex
	personaVectors                map[string][]float64
	mediaGCMu                     sync.Mutex
	taskRunMu                     sync.Mutex
	taskRunCancels                map[string]context.CancelFunc
	taskOperationMu               sync.Mutex
	taskOperations                map[string]bool
	ephemeralSearchMu             sync.Mutex
	ephemeralSearchQueries        map[string][]string
	ephemeralSearchCache          map[string]string
	// durableJobRun is injectable for deterministic control-plane tests. In
	// production it remains nil and the worker reuses the normal generate loop.
	durableJobRun                func(context.Context, runRecord, string) (agentReply, error)
	webFetchAllowLoopbackForTest bool
	allowLiveMediaExcuseForTest  bool
	testMediaExcuseTargets       []runtimeProviderTarget
	videoAsyncHandoffAfter       time.Duration
	mcpRegistryBaseURL           string
	clawhubBaseURL               string
	fxtwitterBaseURL             string
	memoryPruneInitialDone       chan struct{}
	memoryPruneInitialOnce       sync.Once
	systemEnvMu                  sync.RWMutex
	systemEnv                    systemEnvPolicy
	systemEnvPresent             map[string]bool
	mcpDiscoverMu                sync.RWMutex
	mcpDiscoverCache             map[string]mcpDiscoverCacheEntry
	baseModelTimeout             time.Duration
	baseVideoAsyncHandoffAfter   time.Duration
	baseSearchBaseURL            string
	baseCentralPointsURL         string
	centralPointsManaged         bool
	workFileActions              sync.Map // job ID -> active local file action
	workbenchMu                  sync.Mutex
	workbenchEng                 *workbench.Engine
}

type transportAttachment struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	SourceURL  string `json:"sourceUrl"`
	Name       string `json:"name,omitempty"`
	MimeType   string `json:"mimeType,omitempty"`
	LocalPath  string `json:"localPath,omitempty"`
	SenderRef  string `json:"senderRef,omitempty"`
	MessageID  string `json:"messageId,omitempty"`
	ThreadKey  string `json:"threadKey,omitempty"`
	ObservedAt string `json:"observedAt,omitempty"`
}

type transportMention struct {
	Key         string `json:"key"`
	DisplayName string `json:"displayName,omitempty"`
	IsBot       bool   `json:"isBot,omitempty"`
}

type transportReplyReference struct {
	MessageID         string `json:"messageId"`
	SenderKey         string `json:"senderKey,omitempty"`
	SenderDisplayName string `json:"senderDisplayName,omitempty"`
	Text              string `json:"text,omitempty"`
}

type transportEvent struct {
	SchemaVersion     int    `json:"schemaVersion"`
	EventID           string `json:"eventId"`
	Transport         string `json:"transport"`
	TransportInstance string `json:"transportInstance"`
	Conversation      struct {
		Key       string `json:"key"`
		Kind      string `json:"kind"`
		ThreadKey string `json:"threadKey,omitempty"`
	} `json:"conversation"`
	Sender struct {
		Key         string `json:"key"`
		DisplayName string `json:"displayName"`
	} `json:"sender"`
	Message struct {
		ID          string                   `json:"id,omitempty"`
		Text        string                   `json:"text"`
		Attachments []transportAttachment    `json:"attachments"`
		ReplyTo     *transportReplyReference `json:"replyTo,omitempty"`
		Mentions    []transportMention       `json:"mentions,omitempty"`
	} `json:"message"`
	ReplyHandle string `json:"replyHandle"`
	OccurredAt  string `json:"occurredAt"`
	Flags       struct {
		IsWake       bool `json:"isWake"`
		IsAdmin      bool `json:"isAdmin"`
		IsMentionBot bool `json:"isMentionBot"`
		IsAtOthers   bool `json:"isAtOthers"`
		IsCommand    bool `json:"isCommand"`
		IsAtAll      bool `json:"isAtAll"`
	} `json:"flags"`
	Privacy struct {
		Transient []string `json:"transient"`
	} `json:"privacy"`
}

type runRecord struct {
	ID                string
	EventID           string
	MessageID         string
	ReplyToMessageID  string
	ThreadKey         string
	Transport         string
	TransportInstance string
	ReplyHandle       string
	ConversationRef   string
	ConversationKind  string
	SenderRef         string
	AgentInstanceID   string
	MemoryNamespace   string
	PersonaID         string
	InputCipher       []byte
	State             string
	IsAdmin           bool
	IsWake            bool
	IsMentionBot      bool
	OwnershipReason   string
	CreatedAt         string
	Attachments       []transportAttachment
	AttachmentCipher  []byte
}

type prepareResponse struct {
	Data preparedRuntimeData `json:"data"`
}

type preparedRuntimeData struct {
	Transport            string                     `json:"transport"`
	Lane                 string                     `json:"lane"`
	SenderAuthority      string                     `json:"senderAuthority"`
	RelationshipStage    string                     `json:"relationshipStage"`
	DetectedEmotion      string                     `json:"detectedEmotion"`
	LegacyModel          string                     `json:"legacyModel"`
	RouteDecision        nativeRouteDecision        `json:"routeDecision"`
	SelectedModel        *string                    `json:"selectedModel"`
	CompiledSystemPrompt string                     `json:"compiledSystemPrompt"`
	WorldbookContext     nativeWorldbookContext     `json:"worldbookContext"`
	PersonaSampleContext nativePersonaSampleContext `json:"personaSampleContext"`
	PersonaTraitContext  nativePersonaTraitContext  `json:"personaTraitContext"`
	RAGContext           nativeRAGContext           `json:"ragContext"`
	ToolPolicy           runtimeToolPolicy          `json:"toolPolicy"`
	MessagePolicy        json.RawMessage            `json:"messagePolicy"`
	ActivePersona        *nativeActivePersona       `json:"activePersona"`
	Skills               []runtimeSkill             `json:"skills"`
}

func (d preparedRuntimeData) decodedMessagePolicy() runtimeMessagePolicy {
	var policy runtimeMessagePolicy
	_ = json.Unmarshal(d.MessagePolicy, &policy)
	return policy
}

type providerPolicyConfig struct {
	APIBase         string   `json:"apiBase"`
	DefaultModel    string   `json:"defaultModel"`
	FallbackModels  []string `json:"fallbackModels"`
	ProviderRetries int      `json:"providerRetries"`
	MaxAgentSteps   int      `json:"maxAgentSteps"`
	ToolCallTimeout int      `json:"toolCallTimeoutSeconds"`
	Streaming       bool     `json:"streaming"`
	CredentialRef   string   `json:"credentialRef"`
	ProviderID      string   `json:"providerId"`
}

func NewAgentRuntime(config RuntimeConfig) (*AgentRuntime, error) {
	centralPoints, centralErr := newCentralPointsClient(config.CentralPointsURL, config.CentralPointsToken)
	if centralErr != nil {
		return nil, centralErr
	}
	if strings.TrimSpace(config.DatabasePath) == "" {
		return nil, errors.New("ERDAI_RUNTIME_DATABASE is required")
	}
	if strings.TrimSpace(config.ConfigDatabasePath) == "" {
		return nil, errors.New("ERDAI_CONFIG_DATABASE is required")
	}
	// A fresh private installation may not have business credentials yet. Keep
	// the authenticated management plane available so the operator can fill
	// them in; runtime authorization and model calls remain unavailable until
	// the corresponding credentials are configured.
	if token := strings.TrimSpace(config.RuntimeToken); token != "" && len(token) < 32 {
		return nil, errors.New("ERDAI_RUNTIME_TOKEN must contain at least 32 characters")
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(config.EncryptionKey))
	if err != nil || len(key) != 32 {
		return nil, errors.New("ERDAI_RUN_ENCRYPTION_KEY must be base64 for exactly 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	runtimeCloned, cloneErr := runtimeDBTemplateCache.CloneIfFresh(
		config.DatabasePath,
		sqliteTestFastMode && !sameDatabasePath(config.DatabasePath, config.ConfigDatabasePath),
		func(tmpPath string) error {
			tmpDB, openErr := sql.Open("sqlite", tmpPath)
			if openErr != nil {
				return openErr
			}
			tmpDB.SetMaxOpenConns(1)
			defer tmpDB.Close()
			if pErr := applySQLitePragmas(tmpDB); pErr != nil {
				return pErr
			}
			if sErr := initRuntimeCoreSchema(tmpDB); sErr != nil {
				return sErr
			}
			tmpRuntime := &AgentRuntime{db: tmpDB, aead: aead}
			dummyKey := make([]byte, 32)
			memStore, mErr := NewMemoryGroupStore(tmpRuntime, dummyKey)
			if mErr != nil {
				return mErr
			}
			if mErr = memStore.InitSchema(context.Background()); mErr != nil {
				return mErr
			}
			mqStore, qErr := newMediaQuotaStore(tmpDB, dummyKey)
			if qErr != nil {
				return qErr
			}
			return mqStore.initSchema(context.Background())
		},
	)
	if cloneErr != nil {
		return nil, cloneErr
	}

	db, err := sqliteutil.Open(config.DatabasePath, sqliteTestFastMode)
	if err != nil {
		return nil, err
	}
	if !runtimeCloned {
		if err = initRuntimeCoreSchema(db); err != nil {
			db.Close()
			return nil, err
		}
	}
	return finishNewAgentRuntimeInit(config, db, aead, key, centralPoints, runtimeCloned)
}

func finishNewAgentRuntimeInit(config RuntimeConfig, db *sql.DB, aead cipher.AEAD, key []byte, centralPoints *centralPointsClient, runtimeCloned bool) (*AgentRuntime, error) {
	timeout := config.ModelTimeout
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	client := config.HTTPClient
	if client == nil {
		// Default Transport keeps only 2 idle conns per host; parallel
		// tool calls + provider fallback to the same host then re-handshake
		// TLS repeatedly. Clone and widen the pool.
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.MaxIdleConnsPerHost = 16
		transport.IdleConnTimeout = 90 * time.Second
		client = &http.Client{Timeout: timeout, Transport: transport}
	}
	searchBaseURL := strings.TrimSpace(config.SearchBaseURL)
	if searchBaseURL == "" {
		searchBaseURL = defaultSearchBaseURL
	}
	if _, sErr := secureSearchBase(searchBaseURL); sErr != nil {
		db.Close()
		return nil, sErr
	}
	var sharedConfigDB *sql.DB
	if sameDatabasePath(config.DatabasePath, config.ConfigDatabasePath) {
		sharedConfigDB = db
	}
	configStore, err := openCoreConfigStoreWithDB(config.ConfigDatabasePath, sharedConfigDB)
	if err != nil {
		db.Close()
		return nil, err
	}
	if configStore != nil {
		configStore.mediaDir = strings.TrimSpace(config.MediaDir)
		configStore.aead = aead
	}
	var readDB *sql.DB
	ownsReadDB := false
	if sharedConfigDB != nil && configStore != nil && configStore.readDB != nil {
		// Unified database mode: share the single read-only pool instead of
		// opening a second identical pool to the same SQLite file.
		readDB = configStore.readDB
	} else if ro, roErr := sqliteutil.OpenReadOnly(config.DatabasePath); roErr == nil && ro != nil {
		readDB = ro
		ownsReadDB = true
	}
	ctx, cancel := context.WithCancel(context.Background())
	runtime := &AgentRuntime{
		db: db, readDB: readDB, ownsReadDB: ownsReadDB, configStore: configStore,
		adminToken:       strings.TrimSpace(config.AdminToken),
		centralPoints:    centralPoints,
		runtimeToken:     strings.TrimSpace(config.RuntimeToken),
		modelAPIKey:      strings.TrimSpace(config.ModelAPIKey),
		grokAPIKey:       strings.TrimSpace(config.GrokAPIKey),
		searchBaseURL:    searchBaseURL,
		imageAPIKey:      strings.TrimSpace(config.ImageAPIKey),
		opsToken:         strings.TrimSpace(config.OpsToken),
		mediaDir:         strings.TrimSpace(config.MediaDir),
		updateRepository: strings.TrimSpace(config.UpdateRepository),
		updateAPIBaseURL: strings.TrimRight(strings.TrimSpace(config.UpdateAPIBaseURL), "/"),
		aead:             aead, client: client, wake: make(chan struct{}, runtimeWorkerCount),
		deliveryWake:                  make(chan struct{}, 4),
		mcpDiscoverCache:              make(map[string]mcpDiscoverCacheEntry),
		lifecycle:                     ctx,
		cancel:                        cancel,
		videoPollInterval:             config.VideoPollInterval,
		videoPollMaxTransientFailures: config.VideoPollMaxTransientFailures,
		safeMode:                      config.SafeMode,
		videoAsyncHandoffAfter:        config.VideoAsyncHandoffAfter,
		videoCancels:                  make(map[uint64]context.CancelFunc),
		memoryPruneInitialDone:        make(chan struct{}),
		systemEnvPresent:              map[string]bool{},
		baseModelTimeout:              timeout,
		baseVideoAsyncHandoffAfter:    config.VideoAsyncHandoffAfter,
		baseSearchBaseURL:             searchBaseURL,
		baseCentralPointsURL:          strings.TrimRight(strings.TrimSpace(config.CentralPointsURL), "/"),
		centralPointsManaged:          centralPoints != nil,
	}
	identityKey := sha256.Sum256(append([]byte("erdai-identity-v1:"), key...))
	runtime.identitySecret = []byte(strings.TrimSpace(config.IdentitySecret))
	if len(runtime.identitySecret) == 0 {
		runtime.identitySecret = identityKey[:]
	}
	runtime.memory, err = NewMemoryGroupStore(runtime, identityKey[:])
	if err == nil && !runtimeCloned {
		err = runtime.memory.InitSchema(ctx)
	}
	if err == nil {
		runtime.mediaQuota, err = newMediaQuotaStore(db, identityKey[:])
	}
	if err == nil && !runtimeCloned {
		err = runtime.mediaQuota.initSchema(ctx)
	}
	if err == nil {
		runtime.localMCP = newLocalMCPHub(db)
		runtime.localMCP.bindRuntime(runtime)
	}
	if err == nil {
		err = recoverInterruptedRuntime(ctx, db)
	}
	if err == nil && !runtimeCloned {
		_, _ = runtime.reconcileCrashedNativeIntents(ctx)
	}
	if err == nil {
		runtime.applySystemEnvPolicy(ctx)
		runtime.loadPrivatePersonaPacks()
	}
	if err != nil {
		cancel()
		if ownsReadDB && readDB != nil {
			_ = readDB.Close()
		}
		if configStore != nil {
			_ = configStore.Close()
		}
		db.Close()
		return nil, err
	}
	for range runtimeWorkerCount {
		runtime.workers.Add(1)
		go runtime.worker(ctx)
	}
	runtime.startProviderHealthWorker(ctx)
	runtime.startMediaGCWorker(ctx)
	runtime.startOPSStatusWorker(ctx)
	runtime.startMemoryPruneWorker(ctx)
	runtime.startCaptureWorker(ctx)
	runtime.startDurableJobReconciler(ctx)
	runtime.startCompanionReminderWorker(ctx)
	runtime.startCompanionTheaterWorker(ctx)
	runtime.startIdleInstanceRevertWorker(ctx)
	runtime.signalWorker()
	return runtime, nil
}

// startMemoryPruneWorker deletes expired memories on a slow cadence. Reads
// already filter expired rows, but without deletion the ledger's 冲突/过期
// handling never actually reclaims anything.
func (a *AgentRuntime) signalInitialMemoryPruneDone() {
	if a == nil || a.memoryPruneInitialDone == nil {
		return
	}
	a.memoryPruneInitialOnce.Do(func() {
		close(a.memoryPruneInitialDone)
	})
}

func (a *AgentRuntime) startMemoryPruneWorker(ctx context.Context) {
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer a.signalInitialMemoryPruneDone()
		if ctx.Err() != nil {
			return
		}
		if err := a.pruneTaskOptimizationMetadata(ctx, time.Now()); err != nil && ctx.Err() == nil {
			log.Printf("task metadata prune failed: %v", err)
		}
		if _, err := a.pruneHistoricalRuntimeTables(ctx, time.Now()); err != nil && ctx.Err() == nil {
			log.Printf("historical table prune failed: %v", err)
		}
		if a.memory != nil {
			if err := a.memory.PruneExpiredMemories(ctx); err != nil && ctx.Err() == nil {
				log.Printf("initial memory prune failed: %v", err)
			}
		}
		a.signalInitialMemoryPruneDone()
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		tickCount := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				tickCount++
				if err := a.pruneTaskOptimizationMetadata(ctx, time.Now()); err != nil && ctx.Err() == nil {
					log.Printf("task metadata prune failed: %v", err)
				}
				if _, err := a.pruneHistoricalRuntimeTables(ctx, time.Now()); err != nil && ctx.Err() == nil {
					log.Printf("historical table prune failed: %v", err)
				}
				if a.memory == nil {
					continue
				}
				if err := a.memory.PruneExpiredMemories(ctx); err != nil && ctx.Err() == nil {
					log.Printf("memory prune failed: %v", err)
				}
				// Every 24h (4 x 6h), quietly run a zero-cost Dream deduplication & expiry pass
				// followed by the idempotent daily sleep reflection for the active persona.
				if tickCount%4 == 0 && a.db != nil {
					if report, dreamErr := a.runMemoryDream(ctx, "", false); dreamErr != nil && ctx.Err() == nil {
						log.Printf("scheduled memory dream failed: %v", dreamErr)
					} else if dreamErr == nil && (report.Deduplicated > 0 || report.ExpiredCleaned > 0) {
						log.Printf("scheduled memory dream cleaned=%d deduplicated=%d kept=%d", report.ExpiredCleaned, report.Deduplicated, report.Kept)
					}
					if a.configStore != nil {
						if cfg, cfgErr := a.configStore.runtimeConfig(); cfgErr == nil && cfg.ActivePersonaID != nil && *cfg.ActivePersonaID != "" {
							if refl, reflErr := a.configStore.runSleepReflection(ctx, *cfg.ActivePersonaID, "", false, false); reflErr != nil && ctx.Err() == nil {
								log.Printf("scheduled sleep reflection failed: %v", reflErr)
							} else if reflErr == nil && !refl.Skipped {
								log.Printf("scheduled sleep reflection completed for persona=%s date=%s", refl.PersonaID, refl.RunDate)
							}
						}
					}
				}
			}
		}
	}()
}

func runtimeInstanceScopeID(run runRecord) string {
	if value := strings.TrimSpace(run.AgentInstanceID); value != "" {
		return value
	}
	return "legacy-default"
}

func runtimeTransportInstanceScopeID(run runRecord) string {
	if value := strings.TrimSpace(run.TransportInstance); value != "" {
		return value
	}
	return "legacy-default"
}

func (a *AgentRuntime) Close() error {
	if a == nil {
		return nil
	}
	a.closeOnce.Do(func() {
		a.CloseCompanionEventHub()
		if a.cancel != nil {
			a.cancel()
		}
		a.videoMu.Lock()
		videoCancels := make([]context.CancelFunc, 0, len(a.videoCancels))
		for _, cancel := range a.videoCancels {
			videoCancels = append(videoCancels, cancel)
		}
		a.videoMu.Unlock()
		for _, cancel := range videoCancels {
			cancel()
		}
		if mgr := a.platformMgr(); mgr != nil {
			a.closeErr = errors.Join(a.closeErr, mgr.Close())
		}
		a.safePublicMu.Lock()
		if a.safePublicTransport != nil {
			a.safePublicTransport.CloseIdleConnections()
		}
		a.safePublicMu.Unlock()
		if a.ownsReadDB && a.readDB != nil {
			a.closeErr = errors.Join(a.closeErr, a.readDB.Close())
		}
		// Closing the runtime database before waiting interrupts workers that
		// are blocked on a saturated connection pool while shutdown is in
		// progress. Active SQL operations still finish according to database/sql.
		if a.db != nil {
			a.closeErr = errors.Join(a.closeErr, a.db.Close())
			forgetSchemaDB(a.db)
		}
		a.workers.Wait()
		if a.configStore != nil {
			a.closeErr = errors.Join(a.closeErr, a.configStore.Close())
		}
		a.clearGlobalSystemEnvHooks()
	})
	return a.closeErr
}

func (a *AgentRuntime) readOrPrimaryDB() *sql.DB {
	if a == nil {
		return nil
	}
	if a.readDB != nil {
		return a.readDB
	}
	return a.db
}

func (a *AgentRuntime) StartPlatformConnectors(ctx context.Context) error {
	manager, err := newPlatformConnectorManager(a)
	if err != nil {
		return err
	}
	a.platformManager.Store(manager)
	manager.Start(ctx)
	return nil
}

// platformMgr returns the platform connector manager, or nil before
// StartPlatformConnectors has run. Connectors now start asynchronously
// after the HTTP servers are up (so a slow Bot platform cannot block the
// companion UI), hence the atomic access.
func (a *AgentRuntime) platformMgr() *platformConnectorManager {
	if a == nil {
		return nil
	}
	return a.platformManager.Load()
}

func (a *AgentRuntime) Handle(w http.ResponseWriter, r *http.Request) bool {
	path := cleanPath(r.URL.Path)
	if a.handleCoreConfig(w, r, path) {
		return true
	}
	if a.handleNativeManagement(w, r, path) {
		return true
	}
	if path == "/api/v1/runtime/media-quotas" {
		a.handleMediaQuotaAdmin(w, r)
		return true
	}
	isTransport := isRuntimeTransportPath(path)
	if !isTransport {
		return false
	}
	if !a.authorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error": map[string]string{"code": "unauthorized", "message": "runtime token required"},
		})
		return true
	}
	switch {
	case r.Method == http.MethodPost && path == "/api/v1/transport/events":
		a.acceptEvent(w, r)
	case r.Method == http.MethodPost && path == "/api/v1/transport/deliveries/lease":
		a.leaseDeliveries(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/ack"):
		a.ackDelivery(w, r, strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/transport/deliveries/"), "/ack"))
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/fail"):
		a.failDelivery(w, r, strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/transport/deliveries/"), "/fail"))
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/cancel"):
		a.cancelRun(w, strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/runs/"), "/cancel"))
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
	return true
}

func isRuntimeTransportPath(path string) bool {
	path = cleanPath(path)
	return path == "/api/v1/runtime/prepare" ||
		path == "/api/v1/transport/events" ||
		path == "/api/v1/transport/deliveries/lease" ||
		strings.HasPrefix(path, "/api/v1/transport/deliveries/") ||
		(strings.HasPrefix(path, "/api/v1/runs/") && strings.HasSuffix(path, "/cancel"))
}

func (a *AgentRuntime) getRuntimeToken() string {
	if a == nil {
		return ""
	}
	if snap := a.credOverride.Load(); snap != nil && snap.hasRuntime {
		return snap.runtimeToken
	}
	return strings.TrimSpace(a.runtimeToken)
}

func (a *AgentRuntime) getModelAPIKey() string {
	if a == nil {
		return ""
	}
	if snap := a.credOverride.Load(); snap != nil && snap.hasModel {
		return snap.modelAPIKey
	}
	return strings.TrimSpace(a.modelAPIKey)
}

func (a *AgentRuntime) getGrokAPIKey() string {
	if a == nil {
		return ""
	}
	if snap := a.credOverride.Load(); snap != nil && snap.hasGrok {
		return snap.grokAPIKey
	}
	return strings.TrimSpace(a.grokAPIKey)
}

func (a *AgentRuntime) getImageAPIKey() string {
	if a == nil {
		return ""
	}
	if snap := a.credOverride.Load(); snap != nil && snap.hasImage {
		return snap.imageAPIKey
	}
	return strings.TrimSpace(a.imageAPIKey)
}

func (a *AgentRuntime) getOpsToken() string {
	if a == nil {
		return ""
	}
	if snap := a.credOverride.Load(); snap != nil && snap.hasOps {
		return snap.opsToken
	}
	return strings.TrimSpace(a.opsToken)
}

// safePublicClient returns an HTTP client pinned to SafePublicDialContext with
// Proxy disabled and redirect re-validation, reusing a shared keep-alive
// transport that is closed in AgentRuntime.Close().
func (a *AgentRuntime) safePublicClient(timeout time.Duration) *http.Client {
	if a == nil {
		return netguard.NewSafePublicHTTPClientWithTransport(nil, timeout, false)
	}
	if a.webFetchAllowLoopbackForTest {
		return netguard.NewSafePublicHTTPClientWithTransport(netguard.NewSafePublicTransport(true), timeout, true)
	}
	a.safePublicMu.Lock()
	tr := a.safePublicTransport
	if tr == nil {
		tr = netguard.NewSafePublicTransport(false)
		a.safePublicTransport = tr
	}
	a.safePublicMu.Unlock()
	return netguard.NewSafePublicHTTPClientWithTransport(tr, timeout, false)
}

func (a *AgentRuntime) authorized(r *http.Request) bool {
	token := a.getRuntimeToken()
	if token == "" {
		return false
	}
	raw := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	left := sha256.Sum256([]byte(raw))
	right := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(left[:], right[:]) == 1
}

func decodeJSONBody(r *http.Request, target any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRuntimeBody+1))
	if err != nil {
		return err
	}
	if len(body) > maxRuntimeBody {
		return errors.New("request body is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(target); err != nil {
		return err
	}
	if err = decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain exactly one JSON value")
	}
	return nil
}

func (a *AgentRuntime) worker(ctx context.Context) {
	defer a.workers.Done()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		for ctx.Err() == nil && a.processNext(ctx) {
		}
		select {
		case <-ctx.Done():
			return
		case <-a.wake:
		case <-ticker.C:
		}
	}
}

func (a *AgentRuntime) signalWorker() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *AgentRuntime) signalDelivery() {
	if a == nil || a.deliveryWake == nil {
		return
	}
	select {
	case a.deliveryWake <- struct{}{}:
	default:
	}
}

func (a *AgentRuntime) processNext(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	// Fast-path empty-queue check on read pool using partial covering index
	// agent_runs_queued_idx so idle worker polls never touch the single writer.
	var hasQueued int
	if err := a.readOrPrimaryDB().QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM agent_runs WHERE state = 'queued' ORDER BY created_at LIMIT 1)`,
	).Scan(&hasQueued); err != nil || hasQueued == 0 {
		return false
	}
	var run runRecord
	// One conversation runs one text generation at a time. Two workers claiming
	// sibling runs in the same conversation is what produced out-of-order
	// deliveries: a newer fast reply landed before an older slow one. Runs in
	// other conversations remain claimable in parallel. A run that already
	// announced progress is a long media/tool task: it releases the lane so a
	// video render never freezes its group's chat. The staleness guard keeps a
	// crashed 'running' row from blocking its conversation forever.
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	staleGuard := now.Add(-10 * time.Minute).Format(time.RFC3339Nano)
	err := a.db.QueryRowContext(ctx, `
		UPDATE agent_runs
		SET state = 'running', updated_at = ?
		WHERE id = (
			SELECT id FROM agent_runs
			WHERE state = 'queued'
			  AND NOT EXISTS (
				SELECT 1 FROM agent_runs busy
				WHERE busy.conversation_ref = agent_runs.conversation_ref
				  AND busy.transport = agent_runs.transport
				  AND busy.transport_instance = agent_runs.transport_instance
				  AND busy.state = 'running'
				  AND busy.id <> agent_runs.id
				  AND busy.updated_at >= ?
				  AND NOT EXISTS (
					SELECT 1 FROM agent_deliveries progress
					WHERE progress.run_id = busy.id AND progress.phase = 'progress'
					  AND progress.status <> 'cancelled'
				  )
			  )
			ORDER BY created_at, rowid LIMIT 1
		) AND state = 'queued'
		RETURNING id, event_id, message_id, reply_to_message_id, thread_key, transport, transport_instance, reply_handle, conversation_ref, conversation_kind, sender_ref, agent_instance_id, memory_namespace, persona_id,
			input_cipher, attachments_cipher, state, is_admin, is_wake, is_mention_bot, ownership_reason, created_at
	`, nowStr, staleGuard).Scan(&run.ID, &run.EventID, &run.MessageID, &run.ReplyToMessageID, &run.ThreadKey,
		&run.Transport, &run.TransportInstance, &run.ReplyHandle, &run.ConversationRef, &run.ConversationKind, &run.SenderRef, &run.AgentInstanceID, &run.MemoryNamespace, &run.PersonaID,
		&run.InputCipher, &run.AttachmentCipher, &run.State, &run.IsAdmin, &run.IsWake, &run.IsMentionBot, &run.OwnershipReason, &run.CreatedAt)
	if err != nil {
		return false
	}
	ctx, releaseTask := a.taskRunContext(ctx, run.ID)
	defer releaseTask()
	runStarted := time.Now()
	_ = a.recordRunStage(run.ID, "run_started", runStarted, nil)
	if len(run.AttachmentCipher) > 0 {
		encoded, decryptErr := a.decrypt(run.AttachmentCipher)
		if decryptErr != nil || json.Unmarshal(encoded, &run.Attachments) != nil {
			_, _ = a.db.ExecContext(ctx, "UPDATE agent_runs SET state = 'failed', error_code = 'attachment_restore_failed', updated_at = ? WHERE id = ?", time.Now().UTC().Format(time.RFC3339Nano), run.ID)
			return true
		}
	}
	message, err := a.decrypt(run.InputCipher)
	reply := agentReply{}
	if err == nil {
		if len(run.Attachments) > 0 {
			a.persistInboundAttachments(ctx, &run)
			a.rememberRecentDocuments(run)
		} else if recent := a.recentDocuments(run, string(message)); len(recent) > 0 {
			run.Attachments = recent
			needsPersist := false
			for _, attachment := range run.Attachments {
				if strings.TrimSpace(attachment.LocalPath) == "" && strings.TrimSpace(attachment.SourceURL) != "" {
					needsPersist = true
					break
				}
			}
			if needsPersist {
				a.persistInboundAttachments(ctx, &run)
				a.rememberRecentDocuments(run)
			}
		}
		effectiveMessage := a.recoverAttachmentContinuationIntent(ctx, run, string(message))
		message = []byte(effectiveMessage)
		if collectedReply, collected := a.tryCollectInboundSticker(ctx, run, effectiveMessage); collected {
			reply = collectedReply
		} else if reusableReply, collected := a.tryCollectReusableMedia(ctx, run, effectiveMessage); collected {
			reply = reusableReply
		} else if directSticker, ok := a.tryDirectPersonaStickerReply(ctx, run, effectiveMessage, false); ok {
			reply = directSticker
		} else if presetPhoto, ok := a.tryServePresetPhoto(ctx, run, effectiveMessage, false); ok {
			reply = presetPhoto
		} else if presetSong, ok := a.tryServePresetSong(ctx, run, effectiveMessage); ok {
			reply = presetSong
		} else if voiceModeReply, ok := a.tryHandleVoiceModeCommand(ctx, run, effectiveMessage); ok {
			reply = voiceModeReply
		} else if applyAvatarReply, ok := a.tryHandleAvatarApplyCommand(ctx, run, effectiveMessage); ok {
			reply = applyAvatarReply
		} else if tryOnReply, ok := a.tryHandleAvatarTryOnCommand(ctx, run, effectiveMessage); ok {
			reply = tryOnReply
		} else {
			reply, err = a.generate(ctx, run, effectiveMessage)
		}
		if ctx.Err() != nil {
			return false
		}
		if err == nil {
			if switchedID := strings.TrimSpace(reply.SwitchedPersonaID); switchedID != "" {
				run.PersonaID = switchedID
			}
			reply = a.maybeAttachPersonaSpeech(ctx, run, effectiveMessage, reply)
			reply = a.maybeAttachPersonaSticker(ctx, run, effectiveMessage, reply)
		}
		if err == nil {
			superseded, supersedeErr := a.supersededByNewerDialogue(ctx, run, reply)
			if supersedeErr != nil {
				err = supersedeErr
			} else if superseded {
				_ = a.finishRunWithoutDelivery(run, "superseded_by_newer_dialogue")
				_ = a.recordRunStage(run.ID, "reply_superseded", runStarted, nil)
				return true
			}
		}
		if err == nil {
			err = a.enqueueAgentReply(run, reply, "")
			if errors.Is(err, errStaleTerminalReply) {
				_ = a.finishRunWithoutDelivery(run, "stale_terminal_discarded")
				_ = a.recordRunStage(run.ID, "reply_discarded_stale", runStarted, nil)
				return true
			}
			_ = a.recordRunStage(run.ID, "generation_completed", runStarted, map[string]any{"hasAttachments": len(reply.Attachments) > 0})
		}
	}
	if err != nil {
		if errors.Is(err, errTaskSuperseded) {
			_ = a.finishRunWithoutDelivery(run, "task_revision_superseded")
			return true
		}
		if errors.Is(err, context.Canceled) && ctx.Err() != nil {
			return false
		}
		if errors.Is(err, errCoreDirectCommandDisabled) {
			_ = a.finishRunWithoutDelivery(run, "persona_command_disabled")
			_ = a.recordRunStage(run.ID, "failure_suppressed", runStarted, map[string]any{"reason": "persona_command_disabled"})
			return true
		}
		if errors.Is(err, errAdminCommandSuppressed) {
			_ = a.finishRunWithoutDelivery(run, "admin_command_suppressed")
			_ = a.recordRunStage(run.ID, "failure_suppressed", runStarted, map[string]any{"reason": "admin_command_suppressed"})
			return true
		}
		if errors.Is(err, errMediaFollowupSuppressed) {
			_ = a.finishRunWithoutDelivery(run, "media_followup_not_found_suppressed")
			_ = a.recordRunStage(run.ID, "failure_suppressed", runStarted, map[string]any{"reason": "media_followup_not_found"})
			return true
		}
		log.Printf("agent run %s failed: %v", run.ID, err)
		if len(reply.Attachments) == 0 && explicitStickerRequest(string(message)) {
			if fallbackSticker, ok := a.tryDirectPersonaStickerReply(ctx, run, string(message), true); ok {
				if enqueueErr := a.enqueueAgentReply(run, fallbackSticker, ""); enqueueErr == nil {
					_ = a.recordRunStage(run.ID, "generation_completed", runStarted, map[string]any{"hasAttachments": true, "stickerFallback": true})
					return true
				}
			}
		}
		failureClass := classifyProviderFailure(err)
		a.stampRunFailureClass(run.ID, failureClass)
		_, errorCode := naturalFailureReply(string(message), err)
		// Once a progress promise has reached the platform, silence is a lie:
		// the member was told work started, so a failure must be said out loud.
		// Without a shipped promise, unaddressed runs fail silently and a burst
		// of newer dialogue from the same member supersedes the failure notice.
		progressShipped := a.progressDeliveryShipped(run.ID)
		if !progressShipped && len(reply.Attachments) == 0 {
			if shouldSuppressSilentFailure(run, errorCode, failureClass, err) {
				_ = a.finishRunWithoutDelivery(run, errorCode)
				_ = a.recordRunStage(run.ID, "failure_suppressed", runStarted, map[string]any{
					"reason": "no_token_silent", "failureClass": failureClass, "errorCode": errorCode,
				})
				return true
			}
			if !failureNoticeAllowed(run) {
				_ = a.finishRunWithoutDelivery(run, errorCode)
				_ = a.recordRunStage(run.ID, "failure_suppressed", runStarted, map[string]any{
					"reason": "unaddressed_failure", "failureClass": failureClass,
				})
				return true
			}
			if superseded, _ := a.supersededByNewerDialogue(ctx, run, agentReply{}); superseded {
				_ = a.finishRunWithoutDelivery(run, "superseded_by_newer_dialogue")
				_ = a.recordRunStage(run.ID, "failure_suppressed", runStarted, map[string]any{
					"reason": "newer_dialogue", "failureClass": failureClass,
				})
				return true
			}
		}
		failureText, errorCode := a.naturalFailureReplyForRun(ctx, run, string(message), err)
		if len(reply.Attachments) > 0 {
			if strings.TrimSpace(reply.Text) == "" {
				reply.Text = "图做好了，先给你。"
			}
		} else {
			reply.Text = failureText
		}
		if enqueueErr := a.enqueueAgentReply(run, reply, errorCode); errors.Is(enqueueErr, errStaleTerminalReply) {
			_ = a.finishRunWithoutDelivery(run, "stale_terminal_discarded")
			_ = a.recordRunStage(run.ID, "reply_discarded_stale", runStarted, nil)
			return true
		}
	}
	_ = a.recordRunStage(run.ID, "outbox_created", runStarted, map[string]any{"error": err != nil})
	return true
}

// shouldSuppressSilentFailure silences runs that have not shipped any visible
// progress promise yet and produced zero usable model/media tokens due to
// upstream timeout, quota/rate-limit, outage, or empty completions, so chat
// rooms are never spammed with "卡超时断线了" boilerplate. Explicit slash
// commands and internal checkpoint failures still speak clearly.
func shouldSuppressSilentFailure(run runRecord, errorCode, failureClass string, err error) bool {
	if err == nil {
		return false
	}
	switch strings.TrimSpace(run.OwnershipReason) {
	case "direct_command", "unknown_command":
		return false
	}
	switch strings.TrimSpace(errorCode) {
	case "task_plan_unavailable", "task_persistence_failed", "task_execution_uncertain":
		return false
	}
	// Media pipeline timeouts/failures (after entering dedicated image/video
	// execution) keep their concise honest closeout as tested by video/media contracts.
	if strings.HasPrefix(strings.TrimSpace(errorCode), "video_generation_") ||
		strings.HasPrefix(strings.TrimSpace(errorCode), "image_generation_") {
		return false
	}
	switch strings.TrimSpace(failureClass) {
	case failureClassTimeout, failureClassQuota, failureClassRateLimit, failureClassUpstreamDown,
		failureClassCredential, failureClassNotConfigured:
		return true
	}
	switch strings.TrimSpace(errorCode) {
	case "generation_timeout", "provider_unavailable", "provider_quota_exhausted",
		"provider_rate_limited", "provider_credential_rejected":
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(lower, "empty content") ||
		strings.Contains(lower, "returned no choices") ||
		strings.Contains(lower, "attempts exhausted") ||
		strings.Contains(lower, "targets exhausted") ||
		strings.Contains(lower, "no eligible provider endpoint")
}

// failureNoticeAllowed reports whether a failed run may deliver a visible
// failure notice. Only members who explicitly addressed the agent — @-mention,
// reply, wake word, direct continuation, or a command — get spoken feedback;
// proactive interjections and keyword-sampled runs fail silently.
func failureNoticeAllowed(run runRecord) bool {
	if run.IsWake || run.IsMentionBot || run.IsAdmin {
		return true
	}
	switch strings.TrimSpace(run.OwnershipReason) {
	case "wake_required", "direct_address", "direct_continuation",
		"direct_command", "unknown_command", "attachment_continuation":
		return true
	default:
		return false
	}
}

func (a *AgentRuntime) progressDeliveryShipped(runID string) bool {
	var count int
	if err := a.db.QueryRow(`SELECT count(*) FROM agent_deliveries
		WHERE run_id = ? AND phase = 'progress' AND status IN ('sending', 'delivered')`,
		runID).Scan(&count); err != nil {
		return false
	}
	return count > 0
}

func (a *AgentRuntime) stampRunFailureClass(runID, failureClass string) {
	if strings.TrimSpace(failureClass) == "" {
		return
	}
	_, _ = a.db.Exec("UPDATE agent_runs SET failure_class = ? WHERE id = ?", failureClass, runID)
}

func (a *AgentRuntime) deriveTransportThreadKey(ctx context.Context, event transportEvent) string {
	if event.Message.ReplyTo != nil && strings.TrimSpace(event.Message.ReplyTo.MessageID) != "" {
		var threadKey string
		err := a.db.QueryRowContext(ctx, `SELECT thread_key FROM agent_transport_events
			WHERE transport = ? AND transport_instance = ? AND conversation_ref = ?
			  AND message_id = ? AND trim(thread_key) <> ''
			ORDER BY created_at DESC LIMIT 1`, event.Transport, event.TransportInstance,
			event.Conversation.Key, strings.TrimSpace(event.Message.ReplyTo.MessageID)).Scan(&threadKey)
		if err == nil && strings.TrimSpace(threadKey) != "" {
			return strings.TrimSpace(threadKey)
		}
		err = a.db.QueryRowContext(ctx, `SELECT r.thread_key FROM platform_sent_delivery_parts p
			JOIN agent_deliveries d ON d.id=p.delivery_id JOIN agent_runs r ON r.id=d.run_id
			WHERE p.message_id=? AND r.transport=? AND r.transport_instance=? AND r.conversation_ref=? AND r.sender_ref=?
			AND trim(r.thread_key)<>'' ORDER BY p.sent_at DESC LIMIT 1`, event.Message.ReplyTo.MessageID, event.Transport,
			event.TransportInstance, event.Conversation.Key, event.Sender.Key).Scan(&threadKey)
		if err == nil && strings.TrimSpace(threadKey) != "" {
			return strings.TrimSpace(threadKey)
		}
	}
	digest := sha256.Sum256([]byte(strings.Join([]string{
		event.TransportInstance, event.Transport, event.Conversation.Key, event.Sender.Key,
	}, "\x00")))
	return "dialogue_" + fmt.Sprintf("%x", digest[:12])
}

func (a *AgentRuntime) supersededByNewerDialogue(ctx context.Context, run runRecord, reply agentReply) (bool, error) {
	if run.ConversationKind != "group" || len(reply.Attachments) > 0 || !supersedableOwnershipReason(run.OwnershipReason) {
		return false, nil
	}
	var policy groupParticipationPolicy
	if err := a.integrationConfig(ctx, "group_chat_policy", &policy); err != nil {
		return false, err
	}
	window := policy.SmartMergeWaitSeconds
	if window <= 0 {
		window = 2
	}
	// The ceiling used to be 5s, which let a slow reply older than 5s slip past
	// the supersede check even when the same member had already moved on.
	if window > 60 {
		window = 60
	}
	var count int
	err := a.db.QueryRowContext(ctx, `SELECT count(*)
		FROM agent_runs newer
		JOIN agent_runs current ON current.id = ?
		WHERE newer.id <> current.id
		  AND newer.agent_instance_id = current.agent_instance_id
		  AND newer.transport = current.transport
		  AND newer.transport_instance = current.transport_instance
		  AND newer.conversation_ref = current.conversation_ref
		  AND newer.sender_ref = current.sender_ref
		  AND newer.thread_key = current.thread_key
		  AND newer.created_at > current.created_at
		  AND (julianday(newer.created_at) - julianday(current.created_at)) * 86400.0 <= ?
		  AND newer.state IN ('queued', 'running', 'waiting_approval', 'completed', 'responding', 'delivered')`, run.ID, window).Scan(&count)
	return count > 0, err
}

func supersedableOwnershipReason(reason string) bool {
	switch strings.TrimSpace(reason) {
	case "wake_required", "direct_address", "direct_continuation", "trigger_keyword",
		"trigger_keyword_local_fallback", "group_participation", "group_participation_local_fallback":
		return true
	default:
		return false
	}
}

func (a *AgentRuntime) finishRunWithoutDelivery(run runRecord, errorCode string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`UPDATE agent_deliveries SET status = 'cancelled', updated_at = ?
		WHERE run_id = ? AND status = 'pending'`, now, run.ID); err != nil {
		return err
	}
	state := "failed"
	if errorCode == "superseded_by_newer_dialogue" || errorCode == "coalesced_by_newer_dialogue" ||
		errorCode == "stale_terminal_discarded" || errorCode == "task_revision_superseded" {
		state = "cancelled"
	}
	if _, err = tx.Exec(`UPDATE agent_runs SET state = ?, error_code = ?, input_cipher = NULL, updated_at = ?
		WHERE id = ?`, state, nullable(errorCode), now, run.ID); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// 静默失败同样让机器人蔫一会儿:没说出口不代表没办砸。
	if a.memory != nil && state == "failed" && failureDeflatesMood(errorCode) {
		_ = a.memory.ObserveBotMoodCue(context.Background(),
			personaConversationRef(run.PersonaID, runtimeScopeFromRun(run).memoryConversationRef()), botMoodDeflated)
	}
	a.signalWorker()
	return nil
}

func (a *AgentRuntime) recoverAttachmentContinuationIntent(ctx context.Context, run runRecord, message string) string {
	if strings.TrimSpace(run.OwnershipReason) != "attachment_continuation" || len(run.Attachments) == 0 {
		return message
	}
	var policy groupParticipationPolicy
	if err := a.integrationConfig(ctx, "group_chat_policy", &policy); err != nil {
		return message
	}
	intent, ok, err := a.recentAttachmentContinuation(
		ctx, run.EventID, runtimeScopeFromRun(run), run.PersonaID,
		run.Attachments, attachmentContinuationWindow(policy),
	)
	if err != nil || !ok || strings.TrimSpace(intent) == "" {
		return message
	}
	return strings.TrimSpace(intent)
}

func (a *AgentRuntime) recordRunStage(runID, stage string, started time.Time, details map[string]any) error {
	if a == nil || a.db == nil || strings.TrimSpace(runID) == "" || strings.TrimSpace(stage) == "" {
		return nil
	}
	if details == nil {
		details = map[string]any{}
	}
	payload, err := json.Marshal(details)
	if err != nil {
		return err
	}
	completed := time.Now().UTC()
	if started.IsZero() {
		started = completed
	}
	ctx := a.lifecycle
	if ctx == nil {
		ctx = context.Background()
	}
	_, err = a.db.ExecContext(ctx, `INSERT INTO run_stage_events
		(run_id, stage, started_at, completed_at, duration_ms, details_json)
		VALUES (?, ?, ?, ?, ?, ?)`, runID, stage,
		started.UTC().Format(time.RFC3339Nano), completed.Format(time.RFC3339Nano),
		completed.Sub(started.UTC()).Milliseconds(), string(payload))
	return err
}
