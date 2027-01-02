// Package bootstrap wires up all application dependencies and exposes a
// runnable *App.
package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/ory/fosite"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/Paca-AI/api/internal/bootstrap/defaultroles"
	"github.com/Paca-AI/api/internal/config"
	userdom "github.com/Paca-AI/api/internal/domain/user"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/platform/cache"
	"github.com/Paca-AI/api/internal/platform/database"
	"github.com/Paca-AI/api/internal/platform/logger"
	"github.com/Paca-AI/api/internal/platform/messaging"
	"github.com/Paca-AI/api/internal/platform/netguard"
	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
	"github.com/Paca-AI/api/internal/platform/secret"
	jwttoken "github.com/Paca-AI/api/internal/platform/token"
	pgRepo "github.com/Paca-AI/api/internal/repository/postgres"
	redisRepo "github.com/Paca-AI/api/internal/repository/redis"
	activitysvc "github.com/Paca-AI/api/internal/service/activity"
	agentsvc "github.com/Paca-AI/api/internal/service/agent"
	annotationsvc "github.com/Paca-AI/api/internal/service/annotation"
	apikeysvc "github.com/Paca-AI/api/internal/service/apikey"
	attachmentsvc "github.com/Paca-AI/api/internal/service/attachment"
	authsvc "github.com/Paca-AI/api/internal/service/auth"
	automationsvc "github.com/Paca-AI/api/internal/service/automation"
	configbundlesvc "github.com/Paca-AI/api/internal/service/configbundle"
	docsvc "github.com/Paca-AI/api/internal/service/doc"
	environmentsvc "github.com/Paca-AI/api/internal/service/environment"
	exportsvc "github.com/Paca-AI/api/internal/service/export"
	filesvc "github.com/Paca-AI/api/internal/service/file"
	gitsvc "github.com/Paca-AI/api/internal/service/git"
	importsvc "github.com/Paca-AI/api/internal/service/importer"
	initiativesvc "github.com/Paca-AI/api/internal/service/initiative"
	mfasvc "github.com/Paca-AI/api/internal/service/mfa"
	notificationsvc "github.com/Paca-AI/api/internal/service/notification"
	notificationhealthsvc "github.com/Paca-AI/api/internal/service/notificationhealth"
	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
	pluginsvc "github.com/Paca-AI/api/internal/service/plugin"
	projectsvc "github.com/Paca-AI/api/internal/service/project"
	projectgroupsvc "github.com/Paca-AI/api/internal/service/projectgroup"
	pushsvc "github.com/Paca-AI/api/internal/service/push"
	rolesvc "github.com/Paca-AI/api/internal/service/role"
	serviceaccountsvc "github.com/Paca-AI/api/internal/service/serviceaccount"
	settingssvc "github.com/Paca-AI/api/internal/service/settings"
	sprintsvc "github.com/Paca-AI/api/internal/service/sprint"
	ssosvc "github.com/Paca-AI/api/internal/service/sso"
	tasksvc "github.com/Paca-AI/api/internal/service/task"
	usersvc "github.com/Paca-AI/api/internal/service/user"
	"github.com/Paca-AI/api/internal/transport/http/handler"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/router"
	"github.com/Paca-AI/api/internal/transport/triggergate"
	"github.com/Paca-AI/api/internal/worker"
	"github.com/Paca-AI/api/migrations"
)

// agentBotUserID is the fixed UUID of the built-in agent bot user seeded on
// startup: the generic "system actor" for automated changes with no human
// actor (see userdom.SystemActorUserID). It cannot log in.
var agentBotUserID = userdom.SystemActorUserID

// App holds the HTTP server and any resources that need graceful shutdown.
type App struct {
	server                 *http.Server
	publisher              *messaging.Publisher
	activityConsumer       *worker.ActivityConsumer
	notificationConsumer   *worker.NotificationConsumer
	deliveryDispatcher     *worker.NotificationDeliveryDispatcher
	pushDispatcher         *worker.NotificationDeliveryDispatcher
	pluginEventConsumer    *worker.PluginEventConsumer
	environmentConsumer    *worker.EnvironmentCommandConsumer
	projectExportConsumer  *worker.ProjectExportConsumer
	projectImportConsumer  *worker.ProjectImportConsumer
	automationConsumer     *worker.AutomationConsumer
	taskAutofillConsumer   *worker.TaskAutofillConsumer
	taskAutoAssignConsumer *worker.TaskAutoAssignConsumer
	agentQueueConsumer     *worker.AgentQueueConsumer
	questionConsumer       *worker.QuestionNotificationConsumer
	commentConsumer        *worker.AssignedCommentConsumer
	dueDateScheduler       *worker.DueDateScheduler
	fileTrashPurger        *worker.FileTrashPurger
	automationRunPurger    *worker.AutomationRunPurger // nil unless AUTOMATION_RUN_RETENTION_DAYS is set
	oauthCleaner           *worker.OAuthCleaner        // nil unless OAUTH_ENABLED
	cronScheduler          *worker.CronScheduler
	changeReconciler       *worker.ChangeReconciler
	docHashBackfill        *worker.DocHashBackfill
	waitScheduler          *worker.WaitScheduler
	gitRouter              *gitsvc.Router
	stopGitRouter          context.CancelFunc
	log                    *slog.Logger
}

// New builds all dependencies and returns a ready-to-run App.
func New(cfg *config.Config) (*App, error) {
	log := logger.New(cfg.Env)
	slog.SetDefault(log)
	for _, warning := range cfg.Warnings() {
		log.Warn("insecure configuration: " + warning)
	}

	// --- Platform -----------------------------------------------------------
	db, err := database.Open(database.Config{
		DSN: cfg.Database.DSN,
	}, log)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}

	redisClient, err := cache.NewClient(cfg.Redis.URL, log)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}

	cacheStore := cache.NewStore(redisClient, "paca:")

	// Per-stream approximate caps chosen for each stream's traffic profile and
	// consumer-group headroom. StreamAgentConversationStatus matches
	// agent-runner's DefaultStatusStreamMaxLen (50,000) so both writers apply
	// the same bound.
	publisher := messaging.NewPublisher(
		redisClient,
		log,
		messaging.WithStreamMaxLen(events.StreamActivities, 100_000),
		messaging.WithStreamMaxLen(events.StreamAgentTriggers, 100_000),
		messaging.WithStreamMaxLen(events.StreamAgentConversationStatus, 50_000),
		messaging.WithStreamMaxLen(events.StreamTaskAssignments, 50_000),
		messaging.WithStreamMaxLen(events.StreamPluginEvents, 50_000),
		messaging.WithStreamMaxLen(events.StreamPluginTriggerEvents, 50_000),
		messaging.WithStreamMaxLen(events.StreamAutomationExternalTriggers, 50_000),
		messaging.WithStreamMaxLen(events.StreamSprintActivities, 50_000),
		messaging.WithStreamMaxLen(events.StreamAgentEnvironmentCommands, 50_000),
	)

	tokenManager := jwttoken.New(cfg.JWT.Secret, cfg.JWT.AccessTTL, cfg.JWT.RefreshTTL)
	// Every authorization decision (route gates, plugin permission checks,
	// effective-permission listings) goes through the IAM authorizer.
	authorizer := pgRepo.NewIAMAuthorizer(db)
	// The "my platform actions" listings, answered by the same engine.
	permissionStore := platformActionsReader{a: authorizer}

	// --- Repositories -------------------------------------------------------
	userRepo := pgRepo.NewUserRepository(db)
	// IAM roles and attachments. The service invalidates the authorizer's
	// cached policies after every committed change, and simulates through the
	// same engine and action registry the gates use.
	roleRepo := pgRepo.NewRoleRepository(db)
	projectGroupRepo := pgRepo.NewProjectGroupRepository(db)
	// Role and attachment changes, and accounts losing their access, are
	// announced to services/realtime so open sockets are re-checked at once.
	iamNotifier := events.NotifyIAMChanges(authorizer, publisher)
	roleService := rolesvc.New(roleRepo, iamNotifier, authorizer, authorizer.Registry(), authorizer.Schema()).WithRealtime(publisher)
	projectRepo := pgRepo.NewProjectRepository(db)
	taskRepo := pgRepo.NewTaskRepository(db)
	// The activity log: one repository and one service behind every
	// entity's timeline, the project feed, the agent tab and comments, and
	// the one Recorder every domain service records its changes through.
	activityRecorder := activitysvc.NewRecorder(publisher)
	activityLog := activitysvc.New(pgRepo.NewActivityRepository(db), projectRepo, activityRecorder)
	notificationRepo := pgRepo.NewNotificationRepository(db)
	sprintRepo := pgRepo.NewSprintRepository(db)
	viewRepo := pgRepo.NewViewRepository(db)
	attachmentRepo := pgRepo.NewAttachmentRepository(db)
	docRepo := pgRepo.NewDocumentRepository(db)
	refreshStore := redisRepo.NewRefreshTokenStore(redisClient)
	pluginRepo := pgRepo.NewPluginRepository(db)
	settingsRepo := pgRepo.NewSettingsRepository(db)
	passwordSetTokenRepo := pgRepo.NewPasswordSetTokenRepository(db)
	rawAutomationRepo := pgRepo.NewAutomationRepository(db)
	// Wraps rawAutomationRepo with a cache for graph reads, invalidated on
	// writes — shared between automationService and automationConsumer
	// below so a node/edge edited via the API is visible to the very next
	// automation event. rawAutomationRepo itself is kept around only for
	// StatusUsedByAutomation, a Postgres-specific check outside the
	// automationdom.Repository interface this decorator implements.
	automationRepo := automationsvc.NewCachedRepository(rawAutomationRepo, cacheStore, cfg.Cache.ConfigTTL, log)

	// --- Schema migration ---------------------------------------------------
	// All statements use CREATE TABLE IF NOT EXISTS / INSERT … ON CONFLICT so
	// they are idempotent and safe to re-run on every startup.
	if err := database.RunMigrationsFS(db.DB, migrations.FS); err != nil {
		return nil, fmt.Errorf("bootstrap: auto-migrate: %w", err)
	}
	log.Info("schema migrations applied")

	// --- Role and admin seeding ---------------------------------------------
	// The shipped platform roles must exist (as system roles) before the
	// bootstrap accounts are given SUPER_ADMIN. Every step is idempotent and
	// touches only the shipped roles and the bootstrap accounts.
	roleSeeder := pgRepo.NewRoleSeedRepository(db)
	shippedRoles, err := seedPlatformRoles(context.Background(), roleSeeder, authorizer, log)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}
	superAdminRoleID := shippedRoles[defaultroles.SuperAdmin]
	if err := seedAdmin(context.Background(), userRepo, roleSeeder, superAdminRoleID, cfg.Admin, log); err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}
	if err := seedAgentBotUser(context.Background(), userRepo, roleSeeder, superAdminRoleID, log); err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}

	// --- Services -----------------------------------------------------------
	authService := authsvc.New(userRepo, tokenManager, refreshStore, cfg.JWT.RefreshTTL, cfg.JWT.RefreshSessionTTL).
		WithSessionStore(redisRepo.NewSessionStore(redisClient))
	// So signing a device out also ends the access token it already holds.
	tokenManager.WithRevocationCheck(refreshStore.IsFamilyRevoked)
	userService := usersvc.New(userRepo, permissionStore).
		WithSessionRevoker(authService).
		WithPasswordSetTokenRepo(passwordSetTokenRepo).
		WithEventPublishing(publisher).
		WithGrantsNotifier(iamNotifier)
	agentRepo := pgRepo.NewAgentRepository(db)
	environmentRepo := pgRepo.NewEnvironmentRepository(db)
	annotationRepo := pgRepo.NewAnnotationRepository(db)
	projectServiceBase := projectsvc.New(projectRepo, taskRepo, agentRepo).
		WithActivityRecorder(activityRecorder).
		WithServiceAccounts(pgRepo.NewServiceAccountRepository(db))
	projectServiceBase = projectServiceBase.WithRoleInvalidator(iamNotifier)
	projectService := projectsvc.NewCachedService(projectServiceBase, cacheStore, cfg.Cache.ProjectTTL, log)
	// Member lists show each member's roles, so changing them drops the cache.
	roleService = roleService.WithMembersCache(projectService)
	groupAccess := projectsvc.NewGroupAccess(projectRepo, projectService, iamNotifier, activityRecorder)
	taskService := tasksvc.NewCachedService(tasksvc.New(taskRepo).WithAutomationStatusChecker(rawAutomationRepo).WithReferenceLookups(sprintRepo, projectRepo).WithActivityRecorder(activityRecorder), cacheStore, cfg.Cache.ConfigTTL, log)
	sprintServiceBase := sprintsvc.New(sprintRepo, taskRepo, publisher)
	sprintService := sprintsvc.NewCachedSprintService(sprintServiceBase, cacheStore, cfg.Cache.SprintTTL, log)
	viewService := sprintsvc.NewCachedViewService(sprintsvc.NewViewService(viewRepo, sprintRepo, taskRepo, publisher), cacheStore, cfg.Cache.SprintTTL, log)
	notificationService := notificationsvc.New(notificationRepo, projectRepo, publisher).
		WithEventPublishing(userRepo, cfg.Server.PublicURL).
		WithTitleLookup(taskRepo, docRepo)
	accessRequests := projectsvc.NewAccessRequests(pgRepo.NewProjectAccessRequestRepository(db), projectRepo, authorizer, notificationService)
	projectServiceBase.WithMemberAddedHook(accessRequests.MemberAdded)
	groupAccess.WithMemberAddedHook(accessRequests.MemberAdded)
	agentService := agentsvc.New(agentRepo, projectService, publisher, pluginRepo)
	// environmentService calls agent-runner via the same AI_AGENT_URL/
	// AI_AGENT_INTERNAL_KEY pair AgentHandler already uses for its fast
	// calls (see environmentsvc.New's doc comment) — not a new config
	// surface — plus StreamAgentEnvironmentCommands (WithRedisClient) for
	// its 3 calls that wait on a Pod/container becoming ready.
	// agentService.WithEnvironmentService below wires it into
	// CreateAgent/UpdateAgent's default_environment_id validation and
	// StartChatSession/StartGlobalChatSession's environment-attach flow.
	environmentService := environmentsvc.New(environmentRepo, cfg.AIAgentURL, cfg.AIAgentInternalKey).
		WithLimits(environmentLimits(cfg.Environments)).
		WithPublisher(publisher).
		WithRedisClient(redisClient)
	agentService = agentService.WithEnvironmentService(environmentService)
	agentService = agentService.WithGrantsNotifier(iamNotifier)
	agentService = agentService.WithGroupAccess(groupAccess)
	// Every agent run started without an HTTP request of its own (task
	// assignment, automation, comment mention) and the description-write
	// trigger go through this gate — see package triggergate. The agent
	// service itself carries no authorization for them.
	triggerGate := triggergate.New(agentService, authorizer, projectRepo, httpmw.AgentRepoLookups{Repo: agentRepo})
	settingsService := settingssvc.New(settingsRepo)
	// encryptor is reused, verbatim, for every at-rest secret in this
	// codebase. A nil encryptor (ENCRYPTION_KEY unset or invalid) is not fatal:
	// every WithEncryptor-style caller then refuses to store a new secret, and
	// still reads one an earlier version stored in plaintext.
	var encryptor *secret.Encryptor
	if cfg.Security.EncryptionKey != "" {
		keyBytes, hexErr := secret.DecodeHexKey(cfg.Security.EncryptionKey)
		if hexErr != nil {
			log.Error("secrets cannot be stored: invalid ENCRYPTION_KEY (64 hex characters expected)", "error", hexErr)
		} else if enc, encErr := secret.NewEncryptor(keyBytes); encErr != nil {
			log.Error("secrets cannot be stored: encryptor init failed", "error", encErr)
		} else {
			encryptor = enc
			agentService = agentService.WithEncryptor(enc)
			// Same Encryptor instance, reused verbatim — an environment's
			// secret_key_encrypted is encrypted at rest exactly like
			// agents.llm_api_key_secret (see migration 000042's own doc
			// comment on that column, and environmentsvc.Service.WithEncryptor).
			environmentService = environmentService.WithEncryptor(enc)
			log.Info("at-rest secret encryption enabled")
		}
	} else {
		// Not fatal: deployments using only ACP-type agents have nothing to
		// encrypt. Anything that would store a secret is refused.
		log.Warn("ENCRYPTION_KEY not set: secrets (agent and project API keys, MCP and environment variable values, call_api headers and bodies, SSO client secrets) cannot be saved; set it with: openssl rand -hex 32")
	}
	// Before anything serves: values an earlier version stored in plaintext.
	if err := pgRepo.EncryptStoredSecrets(context.Background(), db, encryptor, log); err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}
	// IP allow-lists and TOTP second factor, checked after the password. With
	// no enrollments, CIDRs or policy configured (the default) it is a no-op.
	// TOTP enrollment needs the encryptor; without it only the allow-lists work.
	mfaService := mfasvc.New(pgRepo.NewMFARepository(db), encryptor, "Paca")
	// Passkeys need a relying-party identity, taken from PUBLIC_URL; without
	// one they stay off and accounts keep using TOTP.
	// The store is installed either way, so accounts that already registered a
	// passkey keep owing a second factor if the relying party goes missing.
	passkeyRepo := pgRepo.NewPasskeyRepository(db)
	mfaService.WithPasskeyStore(passkeyRepo)
	if rp, ok := mfasvc.RelyingPartyFromURL(cfg.Server.PublicURL, cfg.Server.PasskeyRPID, "Paca"); ok {
		if _, err := mfaService.WithPasskeys(passkeyRepo, redisRepo.NewCeremonyStore(redisClient), rp); err != nil {
			log.Warn("passkeys disabled: invalid relying-party config; accounts with a passkey cannot sign in until it is fixed", "error", err)
		}
	} else {
		log.Warn("PUBLIC_URL not set or invalid: passkeys are disabled; accounts with a passkey cannot sign in until it is set (or an admin resets their MFA)")
	}
	authService.WithLoginGate(mfaService)
	// Wrong-password lockout per username: 10 failures within 15 minutes lock
	// that name for 15 minutes. Held in Redis, so it covers every API instance.
	loginThrottle := redisRepo.NewLoginThrottle(redisClient, 10, 15*time.Minute, 15*time.Minute)
	authService.WithLoginThrottle(loginThrottle)
	// Reassigned (unlike agentService/environmentService above) because
	// projectServiceBase is a local var read again below when wiring
	// ProjectHandler's Jev-config option — WithEncryptor mutates in place,
	// so this is belt-and-suspenders, not load-bearing, but keeps the
	// pointer's provenance obvious at every read site.
	projectServiceBase = projectServiceBase.WithEncryptor(encryptor)
	ssoService := ssosvc.New(pgRepo.NewSSORepository(db), redisRepo.NewSSOStateStore(redisClient, 10*time.Minute),
		userRepo, userService, authService, log).WithEncryptor(encryptor).WithIPCheck(mfaService).
		WithPasswordPolicy(mfaService)
	ssoPrivateHosts, rejectedSSOHosts := ssosvc.NewPrivateHosts(cfg.SSO.PrivateHosts)
	for _, entry := range rejectedSSOHosts {
		log.Warn("SSO_PRIVATE_HOSTS: ignoring entry, only exact ASCII hostnames and IP addresses are accepted", "entry", entry)
	}
	if !ssoPrivateHosts.Empty() {
		log.Warn("SSO may reach private network addresses for these hosts", "hosts", ssoPrivateHosts.Names())
	}
	ssoService.WithPrivateHosts(ssoPrivateHosts)
	go func() {
		warnCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ssoService.WarnUnreachableProviders(warnCtx)
	}()
	// SSO-only mode: turning it on needs an enabled provider, and password
	// set/reset/change is refused to the accounts it keeps off passwords.
	mfaService.WithSSOProviders(ssoService)
	userService.WithPasswordPolicy(mfaService)
	activityService := tasksvc.NewActivityService(activityLog, taskRepo, projectRepo).
		WithNotificationService(notificationService).
		WithAgentTrigger(triggerGate).
		WithAssignedCommentTriggers(agentRepo, projectRepo, pgRepo.NewCommentTriggerRepository(db))
	sprintServiceBase.WithTaskActivity(activityService, taskSnapshot)
	// Retries realtime announcements the creating request could not make. Only
	// meaningful with a publisher; without Valkey there is no realtime channel.
	var deliveryDispatcher *worker.NotificationDeliveryDispatcher
	if publisher != nil {
		deliveryDispatcher = worker.NewNotificationDeliveryDispatcher(notificationRepo, publisher, log)
	}
	// Web Push: subscriptions, per-type preferences and the push dispatcher.
	// The VAPID key pair is generated on first use and stored encrypted when
	// ENCRYPTION_KEY is set.
	pushService := pushsvc.New(pgRepo.NewPushRepository(db), cfg.Server.PublicURL).WithEncryptor(encryptor)
	pushDispatcher := worker.NewNotificationPushDispatcher(notificationRepo, pushService, log)
	notificationConsumer := worker.NewNotificationConsumer(redisClient, notificationService, log, projectRepo, triggerGate).
		WithActivityRecorder(activityService)
	activityConsumer := worker.NewActivityConsumer(redisClient, pgRepo.NewActivityRepository(db), projectRepo, log)
	environmentConsumer := worker.NewEnvironmentCommandConsumer(redisClient, environmentService, log)
	docService := docsvc.New(docRepo, projectRepo).WithRealtime(publisher).WithViews(viewRepo)
	docActivityService := docsvc.NewActivityService(activityLog, docRepo).WithAgentTrigger(triggerGate, projectRepo).WithNotificationService(notificationService)
	automationService := automationsvc.New(automationRepo, taskRepo, projectRepo, publisher).WithEncryptor(encryptor)
	automationConsumer := worker.NewAutomationConsumer(redisClient, automationRepo, taskRepo, taskService, activityService, publisher, log).WithNotifier(notificationService).WithUserSetRecorder(taskRepo)
	taskAutofillConsumer := worker.NewTaskAutofillConsumer(redisClient, taskService, taskRepo, projectService, activityService, encryptor, log)
	taskAutoAssignConsumer := worker.NewTaskAutoAssignConsumer(redisClient, taskService, projectRepo, projectService, activityService, publisher, encryptor, log)
	dueDateScheduler := worker.NewDueDateScheduler(redisClient, automationConsumer, log)
	// Run history is kept forever unless the operator sets a retention.
	var automationRunPurger *worker.AutomationRunPurger
	if days := cfg.Automation.RunRetentionDays; days > 0 {
		automationRunPurger = worker.NewAutomationRunPurger(redisClient, rawAutomationRepo, time.Duration(days)*24*time.Hour, log)
	}
	cronScheduler := worker.NewCronScheduler(redisClient, automationConsumer, log)
	waitScheduler := worker.NewWaitScheduler(redisClient, automationConsumer, log).WithAbandonedRuns(rawAutomationRepo)
	changeReconciler := newChangeReconciler(db, publisher, taskRepo, sprintRepo, log)
	// Fills the content hash on documents written before the column existed.
	docHashBackfill := worker.NewDocHashBackfill(docRepo, log)

	// Object storage — defaults to RustFS; switches to AWS S3 when STORAGE_PROVIDER=s3.
	storageClient, err := newStorageClient(context.Background(), cfg)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: storage client: %w", err)
	}
	if cfg.Storage.Provider != "s3" {
		if err := storageClient.EnsureBucket(context.Background(), cfg.Storage.Bucket); err != nil {
			return nil, fmt.Errorf("bootstrap: ensure storage bucket: %w", err)
		}
	}

	attachmentService := attachmentsvc.New(attachmentRepo, attachmentsvc.NewTaskOwnerChecker(taskRepo), attachmentsvc.NewDocOwnerChecker(docRepo), storageClient, cfg.Storage.Bucket)
	fileRepo := pgRepo.NewFileRepository(db)
	fileService := filesvc.New(fileRepo, attachmentRepo, storageClient, cfg.Storage.Bucket).WithRealtime(publisher).WithTaskActivity(activityService)
	fileTrashPurger := worker.NewFileTrashPurger(redisClient, fileService, log)
	// projectExportService builds asynchronous project exports (a zip of tasks,
	// task comments/activities and docs):
	// the handler only queues them on a Valkey stream, projectExportConsumer
	// runs them and uploads the file to the same object store attachments use.
	projectExportService := exportsvc.New(pgRepo.NewProjectExportRepository(db), projectRepo, projectRepo, taskRepo, sprintRepo, docRepo, pgRepo.NewActivityRepository(db), storageClient, cfg.Storage.Bucket, publisher, log).WithPublicURL(cfg.Server.PublicURL)
	projectExportConsumer := worker.NewProjectExportConsumer(redisClient, projectExportService, log)
	// projectImportService reads a project from another tool (Jira Cloud)
	// into a new project: the handler creates the project and queues the
	// import, projectImportConsumer runs it a batch at a time. The source
	// credentials are kept with the encryptor; without one, imports are
	// refused.
	projectImportService := importsvc.New(pgRepo.NewProjectImportRepository(db), projectService, projectService, projectRepo,
		userRepo, taskRepo, encryptor, publisher, log).WithFiles(storageClient, cfg.Storage.Bucket).WithSchemaCache(taskService)
	projectImportConsumer := worker.NewProjectImportConsumer(redisClient, projectImportService, log)
	// annotationService backs the Paca browser extension's on-page comments
	// (apps/extension) — attachmentRepo satisfies TaskFolderMover
	// directly (its own MoveFileToTaskFolder), and taskService/
	// environmentService/storageClient are the same instances already
	// wired above, not new ones.
	annotationService := annotationsvc.New(annotationRepo, environmentService, taskService, attachmentRepo, attachmentRepo, storageClient, cfg.Storage.Bucket).
		WithPublicURL(cfg.Server.PublicURL).
		WithActivityRecorder(activityService).
		WithTaskAnnouncements(publisher, taskRepo, taskSnapshot).
		WithActivityLog(activityRecorder)
	userService = userService.WithAvatarService(attachmentService)
	agentService = agentService.WithAvatarService(attachmentService)
	// Unlike userService/agentService above, this return value isn't
	// reassigned: projectService (the cached wrapper built from
	// projectServiceBase back at its construction) already holds this same
	// *Service pointer, and WithAvatarService mutates it in place, so the
	// config takes effect through projectService too. Reassigning here would
	// itself go unused (and trip staticcheck's SA4006) since projectServiceBase
	// is never read again after this line.
	projectServiceBase.WithAvatarService(attachmentService)
	settingsService.WithAvatarService(attachmentService)

	// --- API Key management -------------------------------------------------
	apiKeyRepo := pgRepo.NewAPIKeyRepository(db)
	apiKeyService := apikeysvc.New(apiKeyRepo)
	// Request authentication: API keys, plus OAuth access tokens when the
	// authorization server is enabled (#906). The provider is built here so
	// Authn can validate the tokens it issues.
	var apiKeyAuth httpmw.APIKeyAuthenticator = apiKeyService
	var oauthProvider fosite.OAuth2Provider
	var oauthStore *pgRepo.OAuthStore
	if cfg.OAuth.Enabled {
		var err error
		oauthStore = pgRepo.NewOAuthStore(db, []string{oauthsvc.Resource(cfg.Server.PublicURL)})
		oauthProvider, err = oauthsvc.NewProvider(cfg.Server.PublicURL, cfg.OAuth, oauthStore)
		if err != nil {
			return nil, fmt.Errorf("oauth provider: %w", err)
		}
		apiKeyAuth = httpmw.WithOAuth(apiKeyService, oauthsvc.NewAuthenticator(oauthProvider, userRepo, cfg.Server.PublicURL).
			WithAgents(agentRepo).
			WithUseTracker(oauthStore))
	}
	// Dead OAuth rows (#906) are removed hourly when the server is on.
	var oauthCleaner *worker.OAuthCleaner
	if oauthStore != nil {
		oauthCleaner = worker.NewOAuthCleaner(redisClient, oauthStore, log)
	}
	serviceAccountService := serviceaccountsvc.New(pgRepo.NewServiceAccountRepository(db)).WithGrantsNotifier(iamNotifier)
	serviceAccountService.WithAvatarService(attachmentService)
	// An agent authenticates with its own API key (an api_keys row of its
	// account) and acts with its own permissions only; there is no shared
	// agent key and no way to act on behalf of a user.

	// --- Plugin infrastructure ----------------------------------------------
	// sqlx.DB embeds *sql.DB; plugin infrastructure uses the raw driver interface.
	sqlDB := db.DB

	pluginStore, err := pluginrt.NewStore(context.Background(), pluginrt.StoreConfig{
		Store:       cfg.Plugins.Store,
		WASMDir:     cfg.Plugins.WASMDir,
		FrontendDir: cfg.Plugins.FrontendDir,
		MCPDir:      cfg.Plugins.MCPDir,
		SkillsDir:   cfg.Plugins.SkillsDir,
		S3Bucket:    cfg.Storage.Bucket,
		S3Prefix:    cfg.Plugins.S3Prefix,
		S3Region:    cfg.Storage.Region,
		// Reuse the attachment storage client so PLUGINS_STORE=s3 honours the
		// same endpoint and credentials (RustFS or AWS) as the rest of the app.
		S3Client: storageClient.Raw(),
	})
	if err != nil {
		return nil, fmt.Errorf("bootstrap: plugin store: %w", err)
	}

	pluginMigrationRunner := pluginrt.NewMigrationRunner(sqlDB, cfg.Database.DSN, pluginStore, log)

	// settingsReader resolves live branding for the paca.settings_get host
	// function so plugin-rendered content reflects an admin's logo/color
	// changes immediately, rather than a value baked in earlier — see
	// pluginrt.SettingsReader's doc comment.
	settingsReader := pluginrt.SettingsReaderFunc(func(ctx context.Context) (pluginrt.BrandingSnapshot, error) {
		ws, err := settingsService.Get(ctx)
		if err != nil {
			return pluginrt.BrandingSnapshot{}, err
		}
		var snap pluginrt.BrandingSnapshot
		if ws.BrandName != nil {
			snap.BrandName = *ws.BrandName
		}
		if ws.PrimaryColorLight != nil {
			snap.PrimaryColorLight = *ws.PrimaryColorLight
		}
		if ws.PrimaryColorDark != nil {
			snap.PrimaryColorDark = *ws.PrimaryColorDark
		}
		if logoURL, _ := attachmentService.ResolveAvatarURL(ctx, ws.LogoKey); logoURL != nil {
			snap.LogoURL = *logoURL
		}
		return snap, nil
	})

	// passwordSetTokenIssuer backs the paca.password_set_token_issue host
	// function with userService's existing token issuance — a plugin calls
	// this on demand, per user_id, rather than the raw token ever being
	// embedded in the user.created event payload every subscriber receives.
	passwordSetTokenIssuer := pluginrt.PasswordSetTokenIssuerFunc(userService.IssuePasswordSetToken)

	fetchPrivateHosts, rejectedHosts := netguard.NewPrivateHosts(
		cfg.Plugins.FetchPrivateHosts,
		netguard.WithAllowCGNAT(cfg.Plugins.FetchAllowCGNAT),
	)
	for _, entry := range rejectedHosts {
		log.Warn("PLUGIN_FETCH_PRIVATE_HOSTS: ignoring entry, only exact ASCII hostnames are accepted (punycode for international names, no leading or trailing dot)", "entry", entry)
	}
	if !fetchPrivateHosts.Empty() {
		log.Warn("paca.fetch may reach private network addresses for these hosts", "hosts", fetchPrivateHosts.Names(), "allow_cgnat", cfg.Plugins.FetchAllowCGNAT)
	}

	jevPrivateHosts, rejectedJevHosts := netguard.NewPrivateHosts(cfg.Jev.PrivateHosts)
	for _, entry := range rejectedJevHosts {
		log.Warn("JEV_PRIVATE_HOSTS: ignoring entry, only exact ASCII hostnames are accepted (punycode for international names, no leading or trailing dot)", "entry", entry)
	}
	if !jevPrivateHosts.Empty() {
		log.Warn("the Jev client may reach private network addresses for these hosts", "hosts", jevPrivateHosts.Names())
	}

	// The Jev clients are built per project at the point of use (jev.
	// ClientForProject), so each consumer just carries the operator's set.
	taskAutofillConsumer.WithJevPrivateHosts(jevPrivateHosts)
	taskAutoAssignConsumer.WithJevPrivateHosts(jevPrivateHosts)
	automationConsumer.WithJevPrivateHosts(jevPrivateHosts)
	// The automation consumer's own outbound client (call_api) keeps its
	// constructor default, netguard.NewSafeHTTPClient: a pooled connection a
	// Jev request opened to an operator-listed private host must not let an
	// unkeyed call_api request reuse it and skip the dial check — resolveJevAnswer
	// uses the per-project client's own transport, so no shared client is needed.

	outboundHostService := pluginsvc.NewOutboundHostService(pgRepo.NewPluginOutboundHostRepository(db), pluginRepo)

	pluginRuntime := pluginrt.NewRuntime(pluginStore, pluginrt.HostServices{
		DB:        sqlDB,
		Log:       log,
		Publisher: publisher,
		// netguard.NewSafeHTTPClient pins the dial to the exact IP validated
		// by isAllowedFetchDomain (runtime.go), closing a DNS-rebinding gap:
		// a plain client re-resolves DNS independently at dial time, so an
		// answer that differs from (or changes after) the check bypasses it
		// entirely — the same vulnerability class as GHSA-cj3q-c44j-q8p9,
		// just a different call site. marketplace.go and installer.go
		// already use netguard for their own clients; this one (paca.fetch,
		// used by every installed plugin's outbound calls) was the one
		// netguard's own package doc says it was built for but never got
		// wired up. PLUGIN_FETCH_PRIVATE_HOSTS relaxes the IP rule for the
		// listed hosts only, for this client only; the pin stays.
		HTTPClient:             netguard.NewPluginFetchClient(30*time.Second, fetchPrivateHosts),
		FetchPrivateHosts:      fetchPrivateHosts,
		OutboundHosts:          outboundHostService,
		SMTPPorts:              cfg.Plugins.SMTPAllowedPorts,
		Authorizer:             authorizer,
		Cache:                  cacheStore,
		SettingsReader:         settingsReader,
		PasswordSetTokenIssuer: passwordSetTokenIssuer,
		Config: map[string]string{
			"ENCRYPTION_KEY": cfg.Security.EncryptionKey,
			"PUBLIC_URL":     cfg.Server.PublicURL,
		},
		EncryptionKeyPlugins: cfg.Plugins.EncryptionKeyPlugins,
	}, pluginrt.ResourceLimits{
		MaxCallDuration:     cfg.Plugins.Limits.MaxCallDuration,
		MaxMemoryPages:      cfg.Plugins.Limits.MaxMemoryPages,
		MaxRequestBodyBytes: cfg.Plugins.Limits.MaxRequestBodyBytes,
		MaxInstances:        cfg.Plugins.Limits.MaxInstances,
		MaxCacheBytes:       cfg.Plugins.Limits.MaxCacheBytes,
		MaxCacheKeys:        cfg.Plugins.Limits.MaxCacheKeys,
		MaxStorageBytes:     cfg.Plugins.Limits.MaxStorageBytes,
		LogLinesPerSecond:   cfg.Plugins.Limits.LogLinesPerSecond,
	}, log)
	marketplaceClient := pluginrt.NewMarketplaceClient(cfg.Plugins.MarketplaceCatalogURL, cfg.Plugins.MarketplaceTimeout)
	installerHTTPClient := &http.Client{Timeout: cfg.Plugins.MarketplaceTimeout}
	pluginInstaller := pluginrt.NewInstaller(pluginStore, installerHTTPClient, log)

	pluginService := pluginsvc.New(pluginRepo).WithPreapprovedPlugins(cfg.Plugins.EncryptionKeyPlugins).WithHostVersion(cfg.Release.Version).WithActionRegistry(authorizer.Registry())

	// Make the actions installed plugins declare known to role validation
	// (a clash between two plugins is logged; the rest are still registered).
	if err := pluginService.SyncActions(context.Background()); err != nil {
		log.Error("plugin: registering declared actions", "error", err)
	}

	// Load all enabled plugins from the DB into the WASM runtime.
	installedPlugins, err := pluginService.ListPlugins(context.Background())
	if err != nil {
		return nil, fmt.Errorf("bootstrap: plugin: list: %w", err)
	}
	// Run per-plugin DB migrations before loading WASM modules.
	for _, p := range installedPlugins {
		if !p.Enabled {
			continue
		}
		if err := pluginMigrationRunner.Run(context.Background(), p.Name); err != nil {
			log.Error("plugin: migration failed", "name", p.Name, "error", err)
		}
	}
	if err := pluginRuntime.LoadAll(context.Background(), installedPlugins); err != nil {
		log.Error("plugin: some plugins failed to load", "error", err)
	}

	// Wire the plugin runtime into the automation engine so
	// plugin-contributed trigger/condition/action node types validate and
	// execute: automationService.WithPluginNodeResolver gates node
	// creation/update (rejecting unrecognized types), automationConsumer.
	// WithPluginRuntime dispatches plugin condition/action nodes mid-walk via
	// the same EvaluateCondition/RunAction WASM bridge HandleRequest uses.
	automationConsumer.WithJevProjectService(projectService, encryptor).WithEncryptor(encryptor)
	// trigger_ai_agent starts an agent conversation without ever touching the
	// task's assignee: task-bound, it dispatches straight to
	// agentService.TriggerTaskAssigned; task-less (a cron/api_trigger/
	// predecessor_done trigger with no target task configured) it instead
	// fires a standalone message via agentService.TriggerDirectMessage.
	// Either way, projectRepo resolves the configured member to its AgentID.
	automationConsumer.WithAgentMessaging(projectRepo, triggerGate)
	// update_sprint/complete_sprint dispatch through sprintService (not
	// sprintRepo directly) so they get the same validation/event-publishing
	// side effects as an HTTP-driven change; sprintRepo alone backs
	// resolveSprintFor's task.SprintID lookup for a Task-triggered walk
	// reaching down into its own sprint.
	automationConsumer.WithSprintService(sprintRepo, sprintService)

	// Reads the same StreamAgentConversationStatus stream automationConsumer
	// does (its own independent consumer group), advancing an agent's
	// parallelism queue whenever one of its conversations reaches a terminal
	// status — see worker.AgentQueueConsumer's doc comment.
	agentQueueConsumer := worker.NewAgentQueueConsumer(redisClient, agentRepo, agentService, log)

	// Notifies a conversation's owner, or the person who made the automation
	// that started it, when its agent asks a question
	// (the ask_user_question MCP tool) — detected from the conversation event
	// stream, so no agent-facing API is involved.
	questionConsumer := worker.NewQuestionNotificationConsumer(redisClient, agentRepo, projectRepo, notificationService, log).
		WithAutomations(automationRepo, authorizer)

	// Lets an agent that opted in react to comments on the tasks it is
	// assigned to without being @-mentioned — detected from the activity
	// stream, so the request that posts a comment does none of it.
	commentConsumer := worker.NewAssignedCommentConsumer(redisClient, activityService, log)

	// Forward every recorded activity (task created/updated/deleted, comments,
	// links, etc.) to subscribed plugins. ActivitySvc appends to the
	// StreamPluginEvents Valkey stream; this consumer reads it back and
	// dispatches to the plugin runtime — the API never calls into the plugin
	// runtime directly when recording an activity.
	pluginEventConsumer := worker.NewPluginEventConsumer(redisClient, pluginRuntime, log)

	pluginHandler := handler.NewPluginHandler(pluginService, pluginRuntime, projectRepo).
		WithRouteAuth(tokenManager, apiKeyAuth, authorizer).
		WithMarketplace(marketplaceClient, pluginInstaller, pluginMigrationRunner)

	agentHandler := handler.NewAgentHandler(triggerGate.WrapService(agentService), cfg.AIAgentURL, cfg.AIAgentInternalKey, cfg.Server.PublicURL).
		WithJevPrivateHosts(jevPrivateHosts).
		WithActivityRecorder(activityService).
		WithActivityLister(activityLog).
		WithMemberRepo(projectRepo).
		WithListScoper(authorizer).
		WithGlobalPermissionReader(permissionStore).
		WithAvatarService(attachmentService).
		WithTaskChecker(attachmentsvc.NewTaskOwnerChecker(taskRepo)).
		WithJevProjectService(projectService, encryptor).
		WithIdentityReader(agentRepo)
	// Configuration bundles: export an Agent's configuration as a
	// paca.config/v1 file, and preview/apply an uploaded one. The model check
	// is the same agent-runner catalogue the agent pages list.
	configBundleService := configbundlesvc.New(agentRepo).
		WithAutomationRepository(rawAutomationRepo).
		WithAgentMemberFinder(agentRepo).
		WithMemberFinder(projectRepo).
		WithBundleWriter(pgRepo.NewConfigBundleRepository(db)).
		WithEnvironmentFinder(environmentRepo).
		WithMembersCacheInvalidator(projectService).
		WithModelChecker(configbundlesvc.NewRunnerModels(cfg.AIAgentURL, nil))
	if encryptor != nil {
		configBundleService = configBundleService.WithEncryptor(encryptor)
	}
	configBundleHandler := handler.NewConfigBundleHandler(configBundleService).WithAuthorizer(authorizer)

	// Git integration: linked repositories, webhook ingest and credential
	// minting. Provider plugins (capability git-provider) are called in-process
	// through the runtime's internal route, never through the HTTP router.
	gitService := gitsvc.New(pgRepo.NewGitRepository(db), gitsvc.NewPluginProviders(pluginRepo, gitsvc.DoerFunc(pluginRuntime.CallInternal))).
		WithPublicURL(cfg.Server.PublicURL).
		WithWebhookBaseURL(cfg.Server.WebhookPublicURL).
		WithAgentNamer(gitAgentLookup{repo: agentRepo}).
		WithAgentDirectory(gitAgentDirectory{repo: agentRepo, failer: agentRepo, publisher: publisher}).
		WithAutomationEmitter(gitAutomationEmitter{pub: publisher}).
		WithTaskGitNotifier(func(ctx context.Context, projectID, taskID uuid.UUID) {
			events.PublishRealtime(ctx, publisher, events.Event{Topic: "git.task.updated", ProjectID: projectID, TaskID: &taskID,
				Payload: map[string]any{"task_id": taskID.String()}})
		})
	// The Git automation nodes (pull request triggers, state condition, merge
	// and comment actions) are core's, so they work the same on every Git
	// platform; the automation engine reaches them next to the plugins' own.
	automationNodes := gitsvc.NewAutomationRuntime(pluginRuntime, gitService)
	automationService.WithPluginNodeResolver(automationNodes)
	automationConsumer.WithPluginRuntime(automationNodes)
	// A deleted project takes its own Git connections with it.
	projectServiceBase.WithDeleteHook(func(ctx context.Context, id uuid.UUID) {
		if err := gitService.PurgeProjectConnections(ctx, id); err != nil {
			log.Warn("git: purging a deleted project's connections", "project_id", id, "error", err)
		}
	})
	// Routes webhook events to agent runs and keeps run status current.
	gitRouter := gitsvc.NewRouter(gitService, gitAgentDirectory{repo: agentRepo, failer: agentRepo, publisher: publisher}, gitRunStarter{agents: agentService}, gitsvc.RouterOptions{}, log)
	gitHandler := handler.NewGitHandler(gitService).WithAgentLookup(gitAgentLookup{repo: agentRepo}).WithOps(gitService)
	environmentHandler := handler.NewEnvironmentHandler(environmentService, cfg.AIAgentInternalKey).
		WithListScoper(authorizer).
		WithDeploymentConfig(cfg.SSHBastionHost, cfg.PortForwardHost).
		WithDockerInSandbox(cfg.DockerInSandbox)
	annotationHandler := handler.NewAnnotationHandler(annotationService).
		WithAnnotationListScoper(authorizer).
		WithAvatarService(attachmentService).
		WithMemberRepo(projectRepo)
	convHandler := handler.NewConversationHandler(agentService).WithMemberRepo(projectRepo).WithConversationListScoper(authorizer)
	automationHandler := handler.NewAutomationHandler(automationService).WithPluginRuntime(automationNodes).WithAutomationListScoper(authorizer)

	// --- Handlers -----------------------------------------------------------
	cookieCfg := handler.CookieConfig{
		Secure:            cfg.Server.CookieSecure,
		AccessTTL:         cfg.JWT.AccessTTL,
		RefreshTTL:        cfg.JWT.RefreshTTL,
		RefreshSessionTTL: cfg.JWT.RefreshSessionTTL,
	}

	authHandler := handler.NewAuthHandler(authService, cookieCfg).WithPasskeyLogin(authService)
	deps := router.Deps{
		TokenManager:        tokenManager,
		APIKeyAuth:          apiKeyAuth,
		IAM:                 authorizer,
		AgentEnvironments:   httpmw.AgentRepoLookups{Repo: agentRepo},
		AgentScopes:         httpmw.AgentRepoLookups{Repo: agentRepo},
		MemberPrincipals:    httpmw.MemberRepoLookup{Repo: projectRepo},
		ChangeHeads:         publisher,
		TaskNumbers:         taskRepo,
		Conversations:       agentRepo,
		ChatSessions:        agentRepo,
		SessionEnvironments: httpmw.AgentRepoLookups{Repo: agentRepo},
		Health:              handler.NewHealthHandler(),
		Version:             handler.NewVersionHandler(cfg.Release, cacheStore, log),
		Auth:                authHandler,
		Session:             handler.NewSessionHandler(authService),
		SSO:                 handler.NewSSOHandler(ssoService, authHandler, cfg.Server.PublicURL),
		MFA:                 handler.NewMFAHandler(mfaService, userRepo).WithLoginThrottle(loginThrottle),
		User:                handler.NewUserHandler(userService, authService).WithAvatarService(attachmentService),
		Role:                handler.NewRoleHandler(roleService),
		Roles:               roleRepo,
		ProjectActivity:     handler.NewProjectActivityHandler(activityLog, attachmentService).WithListScoper(authorizer),
		ProjectExport:       handler.NewProjectExportHandler(projectExportService),
		ProjectImport:       handler.NewProjectImportHandler(projectImportService),
		Project: handler.NewProjectHandler(
			projectService,
			authorizer,
			handler.WithProjectDefaultViews(viewService, taskService),
			handler.WithProjectStatsServices(taskService, userService),
			handler.WithProjectsScoper(authorizer),
			handler.WithProjectWorkspaceTrend(pgRepo.NewWorkspaceTrendRepository(db)),
			handler.WithProjectOpenTaskCounts(taskRepo),
			handler.WithProjectShortlist(pgRepo.NewProjectShortlistRepository(db)),
			handler.WithProjectAccessRequests(accessRequests),
			handler.WithProjectSearch(pgRepo.NewSearchRepository(db)),
			handler.WithProjectAvatarService(attachmentService),
			// projectService, the cached wrapper — not projectServiceBase.
			// UpdateJevConfig writes credentials that every read path then
			// reads back off a cached *projectdom.Project (this handler's own
			// TestJevConfig/GetProject, and the Jev-dependent workers), so a
			// write through the base service would leave save-then-test
			// exercising the credentials the caller just replaced. The
			// wrapper's UpdateJevConfig delegates and drops the cache entry;
			// it picks up the method by assertion, so projectdom.Service
			// still doesn't carry it and its mocks are unaffected (see
			// WithProjectJevConfigService's doc comment).
			handler.WithProjectJevConfigService(projectService, encryptor),
			handler.WithProjectJevPrivateHosts(jevPrivateHosts),
			handler.WithProjectMemberFinder(projectRepo),
		),
		Initiative: handler.NewInitiativeHandler(initiativesvc.New(pgRepo.NewInitiativeRepository(db))).
			WithListScoper(authorizer),
		ProjectGroup: handler.NewProjectGroupHandler(
			projectgroupsvc.New(projectGroupRepo, projectService, activityRecorder, groupAccess), authorizer),
		GroupRoles: projectGroupRepo,
		Task: handler.NewTaskHandler(taskService, viewService, activityService,
			handler.WithTaskListScoper(authorizer),
			handler.WithTaskPublisher(publisher),
			handler.WithTaskAssignedProjectService(projectService),
			handler.WithTaskAvatarService(attachmentService),
			handler.WithTaskNotificationService(notificationService),
			handler.WithTaskAutofillRepository(taskRepo),
			handler.WithTaskMemberRepository(projectRepo)),
		Sprint: handler.NewSprintHandler(sprintService, viewService,
			handler.WithSprintListScoper(authorizer),
			handler.WithSprintDefaultTaskTypes(taskService),
			handler.WithSprintDefaultTaskStatuses(taskService),
		),
		View:       handler.NewViewHandler(viewService).WithViewListScoper(authorizer),
		Attachment: handler.NewAttachmentHandler(attachmentService, fileService, activityService),
		Document: handler.NewDocumentHandler(docService, docActivityService).
			WithPublicURL(cfg.Server.PublicURL).
			WithDocListScoper(authorizer).
			WithDocAuthorizer(authorizer).
			WithDocChanges(docsvc.NewChangesService(docRepo)).
			WithDocAvatarService(attachmentService).
			WithDocNotificationService(notificationService),
		DocFile:            handler.NewDocFileHandler(attachmentService),
		File:               handler.NewFileHandler(fileService, projectService, authorizer).WithListScoper(authorizer),
		FileAreas:          fileRepo,
		FileTasks:          fileRepo,
		DocTrees:           fileRepo,
		Notification:       handler.NewNotificationHandler(notificationService, handler.WithNotificationAvatarService(attachmentService)),
		Push:               handler.NewPushHandler(pushService),
		NotificationHealth: handler.NewNotificationHealthHandler(notificationhealthsvc.New(notificationRepo, worker.NewStreamInspector(redisClient))),
		APIKey:             handler.NewAPIKeyHandler(apiKeyService),
		ServiceAccount:     handler.NewServiceAccountHandler(serviceAccountService, apiKeyService).WithAvatarService(attachmentService),
		Skills:             handler.NewSkillsHandler(pluginService, pluginStore),
		PluginAssets:       handler.NewPluginAssetsHandler(pluginStore),
		Plugin:             pluginHandler,
		PluginOutboundHost: handler.NewPluginOutboundHostHandler(outboundHostService),
		Agent:              agentHandler,
		ConfigBundle:       configBundleHandler,
		Environment:        environmentHandler,
		Git:                gitHandler,
		Annotation:         annotationHandler,
		Conversation:       convHandler,
		Automation:         automationHandler,
		Settings:           handler.NewSettingsHandler(settingsService).WithAvatarService(attachmentService).WithOAuthRedirectDefaults(cfg.OAuth.RedirectURIAllowlist),
		Log:                log,
		CORSAllowedOrigins: cfg.Server.CORSAllowedOrigins,
		AuthRateLimit:      cfg.Server.AuthRateLimit,
	}

	if cfg.OAuth.Enabled {
		deps.OAuthMetadata = handler.NewOAuthMetadataHandler(cfg.Server.PublicURL)
		oauthClients := pgRepo.NewOAuthClientRepository(db)
		// Read per registration so an admin change to the workspace allowlist
		// applies without restarting the API; an unreadable setting falls back
		// to the env default rather than blocking registration.
		redirectAllowlist := func(ctx context.Context) []string {
			ws, err := settingsService.Get(ctx)
			if err != nil {
				log.Warn("oauth redirect allowlist: read settings failed, using env default", "error", err)
				return cfg.OAuth.RedirectURIAllowlist
			}
			if ws.OAuthRedirectURIAllowlist != nil {
				return ws.OAuthRedirectURIAllowlist
			}
			return cfg.OAuth.RedirectURIAllowlist
		}
		deps.OAuthRegister = handler.NewOAuthRegisterHandler(oauthClients, redirectAllowlist)
		deps.OAuthAuthorize = handler.NewOAuthAuthorizeHandler(oauthProvider, cfg.Server.PublicURL)
		agentHandler.WithAgentGrantRevoker(oauthStore)
		deps.OAuthConsent = handler.NewOAuthConsentHandler(oauthProvider, oauthClients, cfg.Server.PublicURL).WithAgents(agentService)
		deps.OAuthToken = handler.NewOAuthTokenHandler(oauthProvider, cfg.Server.PublicURL)
		deps.OAuthRevoke = handler.NewOAuthRevokeHandler(oauthProvider)
		deps.OAuthConnectors = handler.NewOAuthConnectorHandler(oauthStore).WithAgentDisconnect(agentHandler.DisconnectACPBridge)
	}

	httpmw.SetTrustedProxyHops(cfg.Server.TrustedProxyHops)
	engine := router.New(deps)

	srv := &http.Server{
		Addr:         ":" + cfg.Server.Port,
		Handler:      engine,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	return &App{server: srv, publisher: publisher, activityConsumer: activityConsumer, notificationConsumer: notificationConsumer, deliveryDispatcher: deliveryDispatcher, pushDispatcher: pushDispatcher, pluginEventConsumer: pluginEventConsumer, environmentConsumer: environmentConsumer, projectExportConsumer: projectExportConsumer, projectImportConsumer: projectImportConsumer, automationConsumer: automationConsumer, taskAutofillConsumer: taskAutofillConsumer, taskAutoAssignConsumer: taskAutoAssignConsumer, agentQueueConsumer: agentQueueConsumer, questionConsumer: questionConsumer, commentConsumer: commentConsumer, dueDateScheduler: dueDateScheduler, fileTrashPurger: fileTrashPurger, automationRunPurger: automationRunPurger, oauthCleaner: oauthCleaner, cronScheduler: cronScheduler, changeReconciler: changeReconciler, docHashBackfill: docHashBackfill, waitScheduler: waitScheduler, gitRouter: gitRouter, log: log}, nil
}

// platformActionsReader lists a user's or agent's effective platform-level
// IAM actions (iam.Authorizer.EffectiveActions with no project) for the
// /users/me and /agents/me global-permissions endpoints.
type platformActionsReader struct{ a *iam.Authorizer }

func (r platformActionsReader) list(ctx context.Context, p iam.Principal) ([]iam.Action, error) {
	acts, err := r.a.EffectiveActions(ctx, p, "")
	if err != nil {
		return nil, err
	}
	out := make([]iam.Action, len(acts))
	for i, a := range acts {
		out[i] = iam.Action(a)
	}
	return out, nil
}

// ListGlobalPermissions lists a user's platform-level actions.
func (r platformActionsReader) ListGlobalPermissions(ctx context.Context, userID uuid.UUID) ([]iam.Action, error) {
	return r.list(ctx, iam.User(userID.String()))
}

// ListAgentGlobalPermissions lists an agent's platform-level actions.
func (r platformActionsReader) ListAgentGlobalPermissions(ctx context.Context, agentID uuid.UUID) ([]iam.Action, error) {
	return r.list(ctx, iam.Agent(agentID.String()))
}

// Run starts the activity consumers and the HTTP server.
// It returns when the server stops.
func (a *App) Run() error {
	a.log.Info("starting server", "addr", a.server.Addr)
	a.activityConsumer.Start(context.Background())
	a.notificationConsumer.Start(context.Background())
	if a.deliveryDispatcher != nil {
		a.deliveryDispatcher.Start(context.Background())
	}
	if a.pushDispatcher != nil {
		a.pushDispatcher.Start(context.Background())
	}
	a.pluginEventConsumer.Start(context.Background())
	a.environmentConsumer.Start(context.Background())
	a.projectExportConsumer.Start(context.Background())
	a.projectImportConsumer.Start(context.Background())
	a.automationConsumer.Start(context.Background())
	a.taskAutofillConsumer.Start(context.Background())
	a.taskAutoAssignConsumer.Start(context.Background())
	a.agentQueueConsumer.Start(context.Background())
	a.questionConsumer.Start(context.Background())
	a.commentConsumer.Start(context.Background())
	a.dueDateScheduler.Start(context.Background())
	a.fileTrashPurger.Start(context.Background())
	if a.automationRunPurger != nil {
		a.automationRunPurger.Start(context.Background())
	}
	if a.oauthCleaner != nil {
		a.oauthCleaner.Start(context.Background())
	}
	a.cronScheduler.Start(context.Background())
	if a.changeReconciler != nil {
		a.changeReconciler.Start(context.Background())
	}
	a.docHashBackfill.Start(context.Background())
	a.waitScheduler.Start(context.Background())
	gitCtx, stop := context.WithCancel(context.Background())
	a.stopGitRouter = stop
	go a.gitRouter.Run(gitCtx, 0)
	return a.server.ListenAndServe()
}

// Shutdown gracefully stops the server with the given timeout.
func (a *App) Shutdown(ctx context.Context) error {
	a.log.Info("shutting down server")
	a.activityConsumer.Stop()
	a.notificationConsumer.Stop()
	if a.deliveryDispatcher != nil {
		a.deliveryDispatcher.Stop()
	}
	if a.pushDispatcher != nil {
		a.pushDispatcher.Stop()
	}
	a.pluginEventConsumer.Stop()
	a.environmentConsumer.Stop()
	a.projectExportConsumer.Stop()
	a.projectImportConsumer.Stop()
	a.automationConsumer.Stop()
	a.taskAutofillConsumer.Stop()
	a.taskAutoAssignConsumer.Stop()
	a.agentQueueConsumer.Stop()
	a.questionConsumer.Stop()
	a.commentConsumer.Stop()
	a.dueDateScheduler.Stop()
	a.fileTrashPurger.Stop()
	if a.automationRunPurger != nil {
		a.automationRunPurger.Stop()
	}
	if a.oauthCleaner != nil {
		a.oauthCleaner.Stop()
	}
	a.cronScheduler.Stop()
	if a.changeReconciler != nil {
		a.changeReconciler.Stop()
	}
	a.docHashBackfill.Stop()
	a.waitScheduler.Stop()
	if a.stopGitRouter != nil {
		a.stopGitRouter()
	}
	if a.publisher != nil {
		a.publisher.Close()
	}
	return a.server.Shutdown(ctx)
}

// environmentLimits overlays the operator's configuration on the service's
// defaults. config.Load has already validated the quantities.
func environmentLimits(c config.EnvironmentsConfig) environmentsvc.Limits {
	limits := environmentsvc.DefaultLimits()
	limits.AllowedImages = c.AllowedImages
	if c.MaxCPU != "" {
		limits.MaxCPU = resource.MustParse(c.MaxCPU)
	}
	if c.MaxMemory != "" {
		limits.MaxMemory = resource.MustParse(c.MaxMemory)
	}
	if c.MaxDiskGB > 0 {
		limits.MaxDiskGB = c.MaxDiskGB
	}
	return limits
}
