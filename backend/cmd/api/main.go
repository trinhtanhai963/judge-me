package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gofiber/contrib/websocket"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/logger"
	_ "github.com/jackc/pgx/v5/stdlib"

	"vnoj-refresh/internal/bridge"
	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/handlers"
	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/queue"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/internal/services"
	"vnoj-refresh/pkg/auth"
	"vnoj-refresh/pkg/config"
	"vnoj-refresh/pkg/mailer"
	"vnoj-refresh/pkg/media"
	"vnoj-refresh/pkg/quota"
	"vnoj-refresh/pkg/settings"
	"vnoj-refresh/pkg/storage"
)

func main() {
	// 1. Setup Logger
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)

	// Load configuration
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Error("Failed to load configuration", "error", err)
		os.Exit(1)
	}

	// 2. Setup PostgreSQL using standard database/sql with pgx driver
	db, err := sql.Open("pgx", cfg.Database.DSN())
	if err != nil {
		log.Error("Unable to open database connection", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	db.SetMaxOpenConns(cfg.Database.MaxOpenConns)
	db.SetMaxIdleConns(cfg.Database.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.Database.MaxLifetime)

	if err = db.Ping(); err != nil {
		log.Error("Unable to ping database", "error", err)
		os.Exit(1)
	}

	if seeded, err := handlers.EnsureDefaultLanguages(context.Background(), db); err != nil {
		log.Warn("Failed to seed default languages", "error", err)
	} else if seeded > 0 {
		log.Info("Seeded default languages", "count", seeded)
	}

	repo := repositories.New(db)

	// 3. Setup Redis (sessions + caching)
	redisClient, err := cache.NewRedis(cfg.Redis)
	if err != nil {
		log.Error("Failed to connect to Redis", "error", err)
		os.Exit(1)
	}
	defer redisClient.Close()

	jwtManager := auth.NewJWTManager(cfg.JWT.Secret, cfg.JWT.AccessExpiry, cfg.JWT.RefreshExpiry)
	sessions := auth.NewSessionStore(redisClient, cfg.Session.TTL)
	authn := middleware.NewAuthenticator(jwtManager, sessions, cfg.Session.CookieName, repo)
	authn.SetDB(db)
	authn.SetCache(redisClient)

	// 4. Setup RabbitMQ
	rmq, err := queue.NewRabbitMQ(cfg.RabbitMQ.URI, log)
	if err != nil {
		log.Error("Failed to connect to RabbitMQ", "error", err)
		os.Exit(1)
	}
	defer rmq.Close()

	// 4. Setup TCP Bridge Server
	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()

	tasksCh, err := rmq.ConsumeSubmissionsPersistent(bgCtx)
	if err != nil {
		log.Error("Failed to consume submissions", "error", err)
		os.Exit(1)
	}

	rejudgeCh, err := rmq.ConsumeRejudgePersistent(bgCtx)
	if err != nil {
		log.Error("Failed to consume rejudge tasks", "error", err)
		os.Exit(1)
	}

	hub := handlers.NewHub(log)
	hub.EnableRedisPubSub(redisClient)

	// The grader owns all DB writes driven by judge packets.
	grader := bridge.NewGrader(repo, hub, log, nil)

	tcpServer := bridge.NewTCPServer(":"+cfg.Bridge.Port, log, repo, grader, tasksCh)
	tcpServer.JudgeList().SetRuntimeStore(redisClient, 90*time.Second)
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-bgCtx.Done():
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(bgCtx, 3*time.Second)
				tcpServer.JudgeList().PublishRuntimeMatrix(ctx)
				cancel()
			}
		}
	}()
	go func() {
		if err := tcpServer.Start(); err != nil {
			log.Error("TCP server failed", "error", err)
		}
	}()
	defer tcpServer.Close()

	judgeAPI := services.NewJudgeAPIService(repo, rmq, tcpServer.JudgeList(), log, tcpServer)

	// 5. Setup HTTP Handlers
	settingsStore := settings.NewStore(cfg)
	if rows, err := repo.ListMiscConfigs(context.Background()); err != nil {
		log.Warn("Failed to load misc_configs settings", "error", err)
	} else {
		kv := make(map[string]string, len(rows))
		for _, r := range rows {
			if r.Value != nil {
				kv[r.Key] = *r.Value
			}
		}
		settingsStore.ApplyMap(kv)
	}

	mailerSvc := mailer.New(settingsStore)
	settingsHandler := handlers.NewSettingsHandler(repo, settingsStore, mailerSvc)
	socialHandler := handlers.NewSocialHandler(db, repo, redisClient, settingsStore)
	feedsHandler := handlers.NewFeedsHandler(db, settingsStore)
	setupHandler := handlers.NewSetupHandler(db, repo, sessions, cfg.Session, settingsStore)
	authHandler := handlers.NewAuthHandler(repo, jwtManager, sessions, cfg.Session, mailerSvc, settingsStore)
	twoFAHandler := handlers.NewTwoFAHandler(repo, settingsStore)
	twoFAHandler.SetCache(redisClient)
	judgeHandler := handlers.NewJudgeHandler(judgeAPI, repo)
	adminHandler := handlers.NewAdminHandler(repo, judgeAPI)
	userService := services.NewUserService(repo, log)
	userService.SetDB(db)
	userHandler := handlers.NewUserHandler(repo, userService, redisClient)

	problemStore, err := storage.NewLocalStorage(cfg.Storage.BasePath)
	if err != nil {
		log.Error("Failed to initialise storage", "error", err)
		os.Exit(1)
	}
	problemService := services.NewProblemService(repo, log)
	permService := services.NewPermissionService(repo, db)
	permMW := middleware.NewPermissionMiddleware(permService)
	problemHandler := handlers.NewProblemHandler(repo, problemService, permService, problemStore, redisClient, settingsStore)
	problemHandler.SetQuotaDB(db)

	submissionService := services.NewSubmissionService(repo, db, rmq, permService, redisClient, log)
	subHandler := handlers.NewSubmissionHandler(repo, submissionService, judgeAPI, permService)
	subHandler.SetCache(redisClient)

	uploadDir := filepath.Join(cfg.Storage.BasePath, "_uploads")
	spoolDir := filepath.Join(cfg.Storage.BasePath, "_polygon_spool")
	pdfCacheDir := filepath.Join(cfg.Storage.BasePath, "_pdf_cache")
	problemExtras := handlers.NewProblemExtrasHandler(db, repo, permService, problemStore, redisClient)
	polygonHandler := handlers.NewPolygonHandler(db, repo, permService, problemStore, redisClient, spoolDir, pdfCacheDir, log)
	polygonHandler.SetProgressHook(func(userID int32, taskID int64, stage string, progress int, msg string) {
		hub.BroadcastPolygonProgress(taskID, fiber.Map{
			"task_id":  taskID,
			"stage":    stage,
			"progress": progress,
			"message":  msg,
		})
	})
	polygonHandler.SetQuotaHook(func(ctx context.Context, orgID int32, delta int64) error {
		if delta > 0 {
			return quota.ReserveBytes(ctx, db, orgID, delta)
		}
		if delta < 0 {
			return quota.ReleaseBytes(ctx, db, orgID, -delta)
		}
		return nil
	})
	polygonHandler.Queue().AttachRabbitMQ(rmq)
	if err := polygonHandler.Queue().StartRabbitConsumer(bgCtx); err != nil {
		log.Warn("Polygon RabbitMQ consumer unavailable, using DB poll fallback", "error", err)
	}
	polygonHandler.StartWorkers(bgCtx, 2)
	defer polygonHandler.StopWorkers()

	contestExtras := handlers.NewContestExtrasHandler(db, repo, redisClient)
	contestExtras.SetPermissionService(permService)
	if recovered, err := contestExtras.RecoverStalePlagiarismJobs(bgCtx, 15*time.Minute); err != nil {
		log.Warn("Stale plagiarism recovery skipped", "error", err)
	} else if recovered > 0 {
		log.Info("Recovered stale plagiarism jobs", "count", recovered)
	}
	plagQueue := queue.NewPlagiarismQueue(2, 64, contestExtras.ExecutePlagiarismJob, log)
	plagQueue.AttachRabbitMQ(rmq)
	if err := plagQueue.StartRabbitConsumer(bgCtx); err != nil {
		log.Warn("Plagiarism RabbitMQ consumer unavailable, using local worker pool", "error", err)
	}
	plagQueue.Start(bgCtx)
	contestExtras.SetPlagiarismQueue(plagQueue)
	go contestExtras.StartReplayScheduler(bgCtx, 5*time.Minute)

	subExtras := handlers.NewSubmissionExtrasHandler(repo, permService)
	accountExtras := handlers.NewAccountExtrasHandler(db, repo, sessions, cfg.Session, redisClient, uploadDir)
	accountExtras.SetImageProcessor(func(ctx context.Context, data []byte, maxDim int) ([]byte, string, error) {
		out, _, err := media.ConvertToWebP(ctx, data, media.Options{
			MaxWidth:  maxDim,
			MaxHeight: maxDim,
			AllowGIF:  false,
		})
		return out, ".webp", err
	})
	webauthnSvc, err := auth.NewWebAuthnService(auth.WebAuthnConfig{
		RPID:          cfg.WebAuthn.RPID,
		RPDisplayName: cfg.WebAuthn.RPDisplayName,
		RPOrigins:     cfg.WebAuthn.RPOrigins,
	}, func(ctx context.Context, userID int32) ([]auth.WebAuthnCredentialRecord, error) {
		rows, err := db.QueryContext(ctx, `
			SELECT credential_id, public_key, sign_count FROM webauthn_credentials WHERE user_id = $1
		`, userID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []auth.WebAuthnCredentialRecord
		for rows.Next() {
			var rec auth.WebAuthnCredentialRecord
			var signCount int32
			if err := rows.Scan(&rec.CredentialID, &rec.PublicKey, &signCount); err != nil {
				return nil, err
			}
			if signCount > 0 {
				rec.SignCount = uint32(signCount)
			}
			out = append(out, rec)
		}
		return out, rows.Err()
	})
	if err != nil {
		log.Warn("WebAuthn verifier disabled due to configuration error", "error", err)
	} else {
		accountExtras.SetWebAuthnVerifier(webauthnSvc)
		log.Info("WebAuthn verifier enabled", "rp_id", cfg.WebAuthn.RPID, "origins", cfg.WebAuthn.RPOrigins)
	}
	orgExtras := handlers.NewOrgExtrasHandler(db, redisClient)
	orgExtras.SetStorage(problemStore)
	communityExtras := handlers.NewCommunityExtrasHandler(db, redisClient, uploadDir)

	go func() {
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-bgCtx.Done():
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(bgCtx, 2*time.Minute)
				if _, err := quota.ReconcileAllOrgs(ctx, db, problemStore); err != nil {
					log.Warn("Org quota reconciliation failed", "error", err)
				}
				cancel()
			}
		}
	}()

	// Drain durable rejudge_tasks queue reliably across restarts.
	go func() {
		for {
			select {
			case <-bgCtx.Done():
				return
			case d, ok := <-rejudgeCh:
				if !ok {
					return
				}
				var task queue.RejudgeTask
				if err := json.Unmarshal(d.Body, &task); err != nil {
					log.Error("Malformed rejudge task, discarding", "error", err)
					_ = d.Nack(false, false)
					continue
				}
				ctx, cancel := context.WithTimeout(bgCtx, 15*time.Second)
				err := submissionService.Rejudge(ctx, int32(task.SubmissionID))
				cancel()
				if err != nil {
					if errors.Is(err, sql.ErrNoRows) {
						log.Warn("Rejudge skipped missing submission", "submission_id", task.SubmissionID)
						_ = d.Nack(false, false)
					} else {
						log.Error("Rejudge task failed, requeuing", "submission_id", task.SubmissionID, "error", err)
						_ = d.Nack(false, true)
						time.Sleep(500 * time.Millisecond)
					}
					continue
				}
				_ = d.Ack(false)
			}
		}
	}()

	contestService := services.NewContestService(repo, db, permService, redisClient, log)
	ratingService := services.NewRatingService(repo, db, log)
	orgService := services.NewOrganizationService(repo, db, log)
	problemRescore := handlers.NewProblemRescoreHandler(db, repo, redisClient, contestService, problemService, userService, hub)

	// Recompute the author's points and the problem's stats after each grading.
	grader.SetPostGradingHook(func(submissionID int, info repositories.GetSubmissionGradingInfoRow, totalTime float64) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := problemService.UpdateStats(ctx, info.ProblemID); err != nil {
			log.Error("Post-grading problem stats failed", "problem_id", info.ProblemID, "error", err)
		}
		// Invalidate problem rank caches separately for "all" and the submission's
		// language: a user's first PY3 solve updates PY3 rank even if they already
		// hold a better CPP20 score overall.
		var pCode, langKey string
		var langID int32
		var curPts, curTime, curMem float64
		if err := db.QueryRowContext(ctx, `
			SELECT p.code, l.key, s.language_id, COALESCE(s.points, 0), COALESCE(s.time, 0), COALESCE(s.memory, 0)
			FROM submissions s
			JOIN problems p ON p.id = s.problem_id
			JOIN languages l ON l.id = s.language_id
			WHERE s.id = $1
		`, int32(submissionID)).Scan(&pCode, &langKey, &langID, &curPts, &curTime, &curMem); err == nil {
			cur := handlers.RankTuple{Points: curPts, Time: curTime, Memory: curMem, ID: int32(submissionID)}
			var prevAll *handlers.RankTuple
			var pID int32
			var pPts, pTime, pMem float64
			if err := db.QueryRowContext(ctx, `
				SELECT s.id, COALESCE(s.points, 0), COALESCE(s.time, 0), COALESCE(s.memory, 0)
				FROM submissions s
				WHERE s.problem_id = $1 AND s.user_id = $2 AND s.status = 'D' AND s.id <> $3
				ORDER BY COALESCE(s.points, 0) DESC, COALESCE(s.time, 0) ASC, COALESCE(s.memory, 0) ASC, s.id ASC
				LIMIT 1
			`, info.ProblemID, info.UserID, int32(submissionID)).Scan(&pID, &pPts, &pTime, &pMem); err == nil {
				prevAll = &handlers.RankTuple{Points: pPts, Time: pTime, Memory: pMem, ID: pID}
			}
			if handlers.ShouldInvalidateProblemRank(prevAll, cur) {
				cache.InvalidatePrefix(ctx, redisClient, "prob-rank:"+pCode+":all:")
			}

			var prevLang *handlers.RankTuple
			if err := db.QueryRowContext(ctx, `
				SELECT s.id, COALESCE(s.points, 0), COALESCE(s.time, 0), COALESCE(s.memory, 0)
				FROM submissions s
				WHERE s.problem_id = $1 AND s.user_id = $2 AND s.language_id = $3 AND s.status = 'D' AND s.id <> $4
				ORDER BY COALESCE(s.points, 0) DESC, COALESCE(s.time, 0) ASC, COALESCE(s.memory, 0) ASC, s.id ASC
				LIMIT 1
			`, info.ProblemID, info.UserID, langID, int32(submissionID)).Scan(&pID, &pPts, &pTime, &pMem); err == nil {
				prevLang = &handlers.RankTuple{Points: pPts, Time: pTime, Memory: pMem, ID: pID}
			}
			if handlers.ShouldInvalidateProblemRank(prevLang, cur) && langKey != "" {
				cache.InvalidatePrefix(ctx, redisClient, "prob-rank:"+pCode+":"+langKey+":")
			}
		}
		// Only public, non-org problems contribute to a user's points.
		isPublic := info.ProblemIsPublic != nil && *info.ProblemIsPublic
		isOrgPrivate := info.ProblemIsOrgPrivate != nil && *info.ProblemIsOrgPrivate
		if isPublic && !isOrgPrivate {
			if err := userService.CalculatePoints(ctx, info.UserID); err != nil {
				log.Error("Post-grading points recalculation failed", "user_id", info.UserID, "error", err)
			}
		}
		// Contest scoreboards watch for their own topic & recompute.
		if info.ContestObjectID != nil {
			cSub, err := repo.GetContestSubmissionBySubmissionID(ctx, int32(submissionID))
			if err != nil {
				// The submission claims a contest but has no contest_submissions
				// row, so its score can never reach the scoreboard. Never silent.
				log.Error("Contest submission row missing; score will not reach the scoreboard",
					"submission_id", submissionID, "contest_id", *info.ContestObjectID, "error", err)
			} else {
				var casePoints, caseTotal float64
				if info.CasePoints != nil {
					casePoints = *info.CasePoints
				}
				if info.CaseTotal != nil {
					caseTotal = *info.CaseTotal
				}
				contestPoints := cSub.ContestProblemPoints
				partial := (cSub.ContestPartial != nil && *cSub.ContestPartial) && (cSub.ProblemPartial != nil && *cSub.ProblemPartial)

				scaledPoints := services.ScaleSubmissionPoints(casePoints, caseTotal, contestPoints, partial)
				if err := contestService.RecordContestSubmissionAndRecompute(ctx, cSub.ID, cSub.ParticipationID, scaledPoints); err != nil {
					log.Error("Recompute contest participation failed", "submission_id", submissionID, "participation_id", cSub.ParticipationID, "error", err)
				} else {
					hub.BroadcastContestUpdate(int(*info.ContestObjectID), fiber.Map{"type": "update"})
				}
			}
		}
	})

	// Reconcile orphaned QU submissions (e.g. crash/broker outage after DB commit).
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-bgCtx.Done():
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(bgCtx, 15*time.Second)
				n, err := submissionService.ReconcileOrphanedSubmissions(ctx, 2*time.Minute, tcpServer.JudgeList().HasSubmission)
				cancel()
				if err != nil {
					log.Warn("Orphan submission reconcile failed", "error", err)
				} else if n > 0 {
					log.Info("Republished orphaned submissions", "count", n)
				}
			}
		}
	}()

	// 6. Setup Fiber App
	app := fiber.New(fiber.Config{
		ReadTimeout:  cfg.HTTP.ReadTimeout,
		WriteTimeout: cfg.HTTP.WriteTimeout,
		BodyLimit:    cfg.HTTP.BodyLimit,
		// Uniform JSON errors: fiber.NewError otherwise falls back to
		// text/plain, forcing clients to parse two formats.
		ErrorHandler: func(c *fiber.Ctx, err error) error {
			code := fiber.StatusInternalServerError
			if e, ok := err.(*fiber.Error); ok {
				code = e.Code
			}
			return c.Status(code).JSON(fiber.Map{"error": err.Error()})
		},
	})
	app.Use(logger.New())
	app.Use(middleware.CORS(cfg.HTTP.CORSOrigins))

	// Ensure WebSocket upgrade middleware
	app.Use("/ws", func(c *fiber.Ctx) error {
		if websocket.IsWebSocketUpgrade(c) {
			c.Locals("allowed", true)
			return c.Next()
		}
		return fiber.ErrUpgradeRequired
	})

	// Health and readiness checks
	app.Get("/health", func(c *fiber.Ctx) error {
		rmqOK := rmq.IsHealthy()
		consumerOK := rmq.IsConsumerHealthy()
		status := "ok"
		if !rmqOK || !consumerOK {
			status = "degraded"
		}
		return c.JSON(fiber.Map{
			"status":   status,
			"ready":    rmqOK && consumerOK,
			"rabbitmq": rmqOK,
			"consumer": consumerOK,
		})
	})

	app.Get("/ready", func(c *fiber.Ctx) error {
		rmqOK := rmq.IsHealthy()
		consumerOK := rmq.IsConsumerHealthy()
		code := fiber.StatusOK
		status := "ok"
		if !rmqOK || !consumerOK {
			code = fiber.StatusServiceUnavailable
			status = "not_ready"
		}
		return c.Status(code).JSON(fiber.Map{
			"status":   status,
			"rabbitmq": rmqOK,
			"consumer": consumerOK,
		})
	})

	// Setup REST routes
	api := app.Group("/api/v1")
	// Resolve the principal and the contest they are sitting in for every API
	// request, mirroring Django's AuthenticationMiddleware + ContestMiddleware.
	// Doing it here (rather than per-endpoint) is what makes "am I in a contest"
	// the same answer on every page, and is where an expired participation gets
	// cleared.
	api.Use(authn.Optional(), middleware.ContestMiddleware(repo, log))
	api.Get("/site-config", settingsHandler.Public)
	api.Get("/setup/status", setupHandler.Status)
	api.Post("/setup", setupHandler.Complete)

	// StopImpersonate MUST stay outside RequireAdmin because the active session
	// during impersonation belongs to the non-superuser target account.
	api.Post("/admin/impersonate/stop", accountExtras.StopImpersonate)

	adminGroup := api.Group("/admin", authn.RequireStaff())
	adminGroup.Get("/overview", adminHandler.Overview)
	adminGroup.Get("/settings", settingsHandler.Get)
	adminGroup.Put("/settings", settingsHandler.Update)
	adminGroup.Post("/settings/test-email", settingsHandler.TestEmail)
	adminGroup.Get("/users", userHandler.AdminListUsers)
	adminGroup.Post("/users", userHandler.AdminCreateUser)
	adminGroup.Put("/users/:username", userHandler.AdminUpdateUser)
	adminGroup.Post("/users/:username/moderation", userHandler.AdminModerateUser)
	adminGroup.Post("/impersonate/:username", authn.RequireAdmin(), accountExtras.Impersonate)

	authGroup := api.Group("/auth")
	authGroup.Post("/register", authHandler.Register)
	authGroup.Post("/login", authHandler.Login)
	authGroup.Post("/login/webauthn/challenge", accountExtras.BeginLoginWebAuthn)
	authGroup.Post("/login/webauthn", accountExtras.FinishLoginWebAuthn)
	authGroup.Post("/logout", authHandler.Logout)
	authGroup.Post("/refresh", authHandler.Refresh)
	authGroup.Get("/me", authn.RequireAuth(), authHandler.Me)
	authGroup.Post("/forgot-password", authHandler.ForgotPassword)
	authGroup.Post("/reset-password", authHandler.ResetPassword)
	authGroup.Post("/verify-email", authHandler.VerifyEmail)
	authGroup.Post("/resend-verification", authHandler.ResendVerification)
	authGroup.Post("/change-password", authn.RequireAuth(), authHandler.ChangePassword)

	authGroup.Post("/2fa/setup", authn.RequireAuth(), twoFAHandler.Setup)
	authGroup.Post("/2fa/enable", authn.RequireAuth(), twoFAHandler.Enable)
	authGroup.Post("/2fa/disable", authn.RequireAuth(), twoFAHandler.Disable)
	authGroup.Get("/tokens", authn.RequireAuth(), accountExtras.ListTokens)
	authGroup.Post("/tokens", authn.RequireAuth(), accountExtras.CreateToken)
	authGroup.Delete("/tokens/:id", authn.RequireAuth(), accountExtras.DeleteToken)
	authGroup.Get("/oauth/:provider/start", accountExtras.OAuthStart)
	authGroup.Get("/oauth/:provider/callback", accountExtras.OAuthCallback)
	authGroup.Post("/oauth/mfa", accountExtras.CompleteOAuthMFA)
	authGroup.Get("/2fa/webauthn", authn.RequireAuth(), accountExtras.ListWebAuthn)
	authGroup.Post("/2fa/webauthn/challenge", authn.RequireAuth(), accountExtras.WebAuthnChallenge)
	authGroup.Post("/2fa/webauthn", authn.RequireAuth(), accountExtras.RegisterWebAuthn)
	authGroup.Delete("/2fa/webauthn/:id", authn.RequireAuth(), accountExtras.DeleteWebAuthn)
	authGroup.Post("/2fa/scratch-codes", authn.RequireAuth(), accountExtras.RegenerateScratchCodes)
	authGroup.Get("/export-data", authn.RequireAuth(), accountExtras.ExportData)
	authGroup.Get("/impersonation", accountExtras.ImpersonationStatus)

	api.Post("/submit", authn.RequireAuth(), subHandler.Submit)
	api.Get("/templates/:lang", handlers.GetTemplate)

	submissions := api.Group("/submissions", authn.Optional())
	submissions.Get("/", subHandler.List)
	submissions.Get("/diff", subExtras.Diff)
	submissions.Get("/:id", subHandler.Get)
	submissions.Get("/:id/download", subExtras.DownloadSource)
	submissions.Post("/:id/rejudge", authn.RequireStaff(), subHandler.Rejudge)
	submissions.Post("/:id/abort", authn.RequireAuth(), subHandler.Abort)

	// The judge list is public, matching the original site's /status page;
	// everything that controls a judge stays behind RequireStaff.
	api.Get("/judges", judgeHandler.List)

	judgeGroup := api.Group("/judges", authn.RequireStaff())
	judgeGroup.Get("/status", judgeHandler.Status)
	judgeGroup.Post("/", judgeHandler.Create)
	judgeGroup.Delete("/:name", judgeHandler.Delete)
	judgeGroup.Post("/rejudge/:id", judgeHandler.Rejudge)
	judgeGroup.Post("/abort/:id", judgeHandler.Abort)
	judgeGroup.Post("/:name/disconnect", judgeHandler.Disconnect)
	judgeGroup.Post("/:name/disable", judgeHandler.SetDisabled)

	// Contest routes
	api.Get("/contests.ics", contestExtras.ICalFeed)
	contestHandler := handlers.NewContestHandler(contestService, ratingService, hub)
	contestHandler.SetOnRecompute(contestExtras.InvalidateContestReplay)
	contests := api.Group("/contests", authn.Optional())
	contests.Get("/", contestHandler.List)
	contests.Get("/tags", contestExtras.ListContestTags)
	contests.Post("/tags", authn.RequireStaff(), contestExtras.CreateContestTag)
	contests.Get("/tags/:slug/contests", contestExtras.ListContestTagContests)
	contests.Get("/:key", contestHandler.Get)
	contests.Get("/:key/problems", contestHandler.GetProblems)
	contests.Get("/:key/ranking", contestHandler.GetRanking)
	contests.Get("/:key/announcements", contestHandler.ListAnnouncements)
	contests.Post("/:key/join", authn.RequireAuth(), contestHandler.Join)
	contests.Post("/:key/virtual", authn.RequireAuth(), contestHandler.JoinVirtual)
	contests.Post("/:key/leave", authn.RequireAuth(), contestHandler.Leave)
	contests.Post("/", authn.RequireStaff(), contestHandler.Create)
	contests.Put("/:key", authn.RequireStaff(), contestHandler.Update)
	contests.Delete("/:key", authn.RequireStaff(), contestHandler.Delete)
	contests.Post("/:key/clone", authn.RequireStaff(), contestHandler.Clone)
	contests.Post("/:key/recompute", authn.RequireStaff(), contestHandler.Recompute)
	contests.Post("/:key/rate", authn.RequireStaff(), contestHandler.Rate)
	contests.Post("/:key/announcements", authn.RequireStaff(), contestHandler.CreateAnnouncement)
	contests.Delete("/:key/announcements/:id", authn.RequireStaff(), contestHandler.DeleteAnnouncement)
	contests.Get("/:key/participations", authn.RequireStaff(), contestHandler.ListParticipations)
	contests.Post("/:key/participations/:id/disqualify", authn.RequireStaff(), contestHandler.Disqualify)
	contests.Post("/:key/plagiarism", authn.RequireStaff(), contestExtras.RunPlagiarism)
	contests.Get("/:key/plagiarism", authn.RequireStaff(), contestExtras.ListPlagiarismReports)
	contests.Get("/:key/plagiarism/:id", authn.RequireStaff(), contestExtras.GetPlagiarismReport)
	contests.Delete("/:key/plagiarism/:id", authn.RequireStaff(), contestExtras.DeletePlagiarismReport)
	contests.Post("/:key/tags", authn.RequireStaff(), contestExtras.AssignContestTag)
	contests.Delete("/:key/tags/:tagId", authn.RequireStaff(), contestExtras.RemoveContestTag)
	contests.Get("/:key/replay", contestExtras.Replay)
	contests.Get("/:key/event-feed", contestExtras.EventFeed)
	contests.Get("/:key/stats", contestExtras.Stats)
	contests.Post("/:key/make-problems-public", authn.RequireStaff(), contestExtras.MakeProblemsPublic)
	contests.Get("/:key/export", authn.RequireStaff(), contestExtras.ExportContest)

	// Organization routes
	orgHandler := handlers.NewOrganizationHandler(orgService)
	orgs := api.Group("/organizations", authn.Optional())
	orgs.Get("/", orgHandler.List)
	orgs.Post("/", authn.RequireStaff(), orgHandler.Create)
	orgs.Get("/:slug", orgHandler.Get)
	orgs.Put("/:slug", authn.RequireAuth(), orgHandler.Update)
	orgs.Get("/:slug/members", orgHandler.ListMembers)
	orgs.Delete("/:slug/members/:userId", authn.RequireAuth(), orgHandler.KickMember)
	orgs.Post("/:slug/admins", authn.RequireAuth(), orgHandler.SetAdmin)
	orgs.Post("/:slug/join", authn.RequireAuth(), orgHandler.Join)
	orgs.Post("/:slug/leave", authn.RequireAuth(), orgHandler.Leave)
	orgs.Get("/:slug/requests", authn.RequireAuth(), orgHandler.ListRequests)
	orgs.Post("/:slug/requests/:id/approve", authn.RequireAuth(), orgHandler.ApproveRequest)
	orgs.Post("/:slug/requests/:id/reject", authn.RequireAuth(), orgHandler.RejectRequest)
	orgs.Get("/:slug/problems", orgHandler.ListProblems)
	orgs.Get("/:slug/contests", orgHandler.ListContests)
	orgs.Post("/:slug/posts", authn.RequireAuth(), socialHandler.CreateOrgPost)
	orgs.Get("/:slug/usage", orgExtras.Usage)
	orgs.Post("/:slug/usage/reconcile", authn.RequireAuth(), orgExtras.ReconcileUsage)
	orgs.Put("/:slug/quota", authn.RequireStaff(), orgExtras.UpdateQuota)
	orgs.Post("/:slug/problems/bulk-delete", authn.RequireAuth(), orgExtras.BulkDeleteProblems)

	// Social routes: blog posts, comments, notifications, tickets
	posts := api.Group("/posts")
	posts.Get("/", socialHandler.ListPosts)
	posts.Post("/", authn.RequireStaff(), socialHandler.CreatePost)
	posts.Get("/:id", socialHandler.GetPost)
	posts.Put("/:id", authn.RequireAuth(), socialHandler.UpdatePost)
	posts.Delete("/:id", authn.RequireAuth(), socialHandler.DeletePost)
	posts.Post("/:id/vote", authn.RequireAuth(), socialHandler.VotePost)

	comments := api.Group("/comments")
	comments.Get("/", socialHandler.ListComments)
	comments.Post("/", authn.RequireAuth(), socialHandler.CreateComment)
	comments.Put("/:id", authn.RequireAuth(), socialHandler.UpdateComment)
	comments.Delete("/:id", authn.RequireAuth(), socialHandler.DeleteComment)
	comments.Post("/:id/vote", authn.RequireAuth(), socialHandler.VoteComment)
	comments.Get("/:id/revisions", communityExtras.ListCommentRevisions)

	notifs := api.Group("/notifications", authn.RequireAuth())
	notifs.Get("/", socialHandler.ListNotifications)
	notifs.Post("/read", socialHandler.MarkNotificationsRead)
	notifs.Post("/mark-read", socialHandler.MarkNotificationsRead)

	tickets := api.Group("/tickets", authn.RequireAuth())
	tickets.Get("/", socialHandler.ListTickets)
	tickets.Post("/", socialHandler.CreateTicket)
	tickets.Get("/:id", socialHandler.GetTicket)
	tickets.Post("/:id/messages", socialHandler.CreateTicketMessage)
	tickets.Post("/:id/close", socialHandler.CloseTicket)
	tickets.Post("/:id/open", socialHandler.OpenTicket)

	// User routes
	users := api.Group("/users")
	users.Get("/", userHandler.ListUsers)
	users.Get("/:username", userHandler.GetUser)
	users.Put("/:username", authn.RequireAuth(), userHandler.UpdateUser)
	users.Get("/:username/submissions", userHandler.GetUserSubmissions)
	users.Get("/:username/solved", userHandler.GetUserSolved)
	users.Get("/:username/organizations", userHandler.GetUserOrganizations)
	users.Get("/:username/heatmap", userHandler.GetUserHeatmap)
	users.Post("/:username/avatar", authn.RequireAuth(), accountExtras.UploadAvatar)

	// Problem routes. Reads are open (visibility is enforced per-query);
	// writes require an author/curator or staff.
	problems := api.Group("/problems", authn.Optional())
	problems.Get("/", problemHandler.List)
	problems.Get("/random", problemExtras.RandomProblem)
	problems.Post("/import-polygon", authn.RequireStaff(), polygonHandler.ImportPolygon)
	problems.Post("/", authn.RequireStaff(), problemHandler.Create)
	problems.Get("/:code", problemHandler.Get)
	problems.Get("/:code/pdf", polygonHandler.ProblemPDF)
	problems.Get("/:code/editorial", problemExtras.GetEditorial)
	problems.Put("/:code/editorial", authn.RequireAuth(), permMW.RequireProblemEditor(), problemExtras.UpsertEditorial)
	problems.Get("/:code/rank", problemExtras.RankedSubmissions)
	problems.Post("/:code/tags", authn.RequireAuth(), problemExtras.AssignProblemTag)
	problems.Post("/:code/rescore", authn.RequireStaff(), problemRescore.BulkRescore)
	problems.Get("/:code/package", authn.RequireAuth(), permMW.RequireProblemEditor(), problemExtras.ExportPackage)
	problems.Post("/:code/testdata/snapshot", authn.RequireAuth(), permMW.RequireProblemEditor(), problemExtras.CreateTestdataSnapshot)
	problems.Get("/:code/testdata/snapshots", authn.RequireAuth(), permMW.RequireProblemEditor(), problemExtras.ListTestdataSnapshots)
	problems.Get("/:code/testdata/diff", authn.RequireAuth(), permMW.RequireProblemEditor(), problemExtras.TestdataDiff)
	problems.Post("/:code/update-polygon", authn.RequireAuth(), permMW.RequireProblemEditor(), polygonHandler.UpdatePolygon)
	problems.Put("/:code", authn.RequireAuth(), permMW.RequireProblemEditor(), problemHandler.Update)
	problems.Delete("/:code", authn.RequireStaff(), problemHandler.Delete)
	problems.Post("/:code/clone", authn.RequireStaff(), problemHandler.Clone)

	problems.Get("/:code/testdata", authn.RequireAuth(), permMW.RequireProblemEditor(), problemHandler.ListTestData)
	problems.Post("/:code/testdata", authn.RequireAuth(), permMW.RequireProblemEditor(), problemHandler.UploadTestData)
	problems.Post("/:code/testdata/sync-init", authn.RequireAuth(), permMW.RequireProblemEditor(), problemHandler.SyncInitYML)
	problems.Put("/:code/testdata/config", authn.RequireAuth(), permMW.RequireProblemEditor(), problemHandler.UpdateTestDataConfig)
	problems.Put("/:code/testdata/cases", authn.RequireAuth(), permMW.RequireProblemEditor(), problemHandler.ReplaceTestCases)
	problems.Delete("/:code/testdata/files/*", authn.RequireAuth(), permMW.RequireProblemEditor(), problemHandler.DeleteTestDataFile)
	problems.Post("/:code/testcases", authn.RequireAuth(), permMW.RequireProblemEditor(), problemHandler.CreateTestCase)
	problems.Put("/:code/testdata/:id", authn.RequireAuth(), permMW.RequireProblemEditor(), problemHandler.UpdateTestCase)
	problems.Delete("/:code/testdata/:id", authn.RequireAuth(), permMW.RequireProblemEditor(), problemHandler.DeleteTestCase)
	problems.Post("/:code/rejudge", authn.RequireStaff(), subHandler.BatchRejudge)

	api.Get("/problem-groups", problemHandler.ListGroups)
	api.Get("/problem-types", problemHandler.ListTypes)
	api.Get("/languages", problemHandler.ListLanguages)
	api.Get("/languages/matrix", judgeHandler.RuntimeMatrix)

	// Polygon async task status (requester or staff)
	api.Get("/polygon/tasks/:id", authn.RequireAuth(), polygonHandler.GetPolygonTask)

	// Tag groups & Tags (Wave 2)
	tagGroups := api.Group("/tag-groups", authn.Optional())
	tagGroups.Get("/", problemExtras.ListTagGroups)
	tagGroups.Post("/", authn.RequireStaff(), problemExtras.CreateTagGroup)
	tagGroups.Put("/:code", authn.RequireStaff(), problemExtras.UpdateTagGroup)
	tagGroups.Delete("/:code", authn.RequireStaff(), problemExtras.DeleteTagGroup)

	tags := api.Group("/tags", authn.Optional())
	tags.Get("/", problemExtras.ListTags)
	tags.Get("/random", problemExtras.RandomProblem)
	tags.Get("/filter", problemExtras.FilterProblemsByTags)
	tags.Post("/", authn.RequireStaff(), problemExtras.CreateTag)
	tags.Put("/:code", authn.RequireStaff(), problemExtras.UpdateTag)
	tags.Delete("/:code", authn.RequireStaff(), problemExtras.DeleteTag)
	tags.Get("/:code/problems", problemExtras.ListTagProblems)

	// Community, uploads, licenses, flat pages, URL shortener (Wave 5; newsletter & magazine excluded)
	api.Post("/uploads/image", authn.RequireAuth(), communityExtras.UploadImage)
	api.Get("/uploads/image/:name", communityExtras.ServeUploaded("images"))
	api.Get("/uploads/avatars/:name", communityExtras.ServeUploaded("avatars"))
	api.Get("/contributors", communityExtras.Contributors)
	api.Get("/licenses", communityExtras.ListLicenses)
	api.Get("/licenses/:key", communityExtras.GetLicense)
	api.Get("/pages/:slug", communityExtras.GetFlatPage)
	api.Put("/pages/:slug", authn.RequireStaff(), communityExtras.UpsertFlatPage)
	api.Get("/shorteners", authn.RequireStaff(), communityExtras.ListShortURLs)
	api.Post("/shorteners", authn.RequireStaff(), communityExtras.CreateShortURL)
	api.Delete("/shorteners/:slug", authn.RequireStaff(), communityExtras.DeleteShortURL)
	app.Get("/s/:slug", communityExtras.RedirectShortURL)

	// SEO / Syndication feeds
	app.Get("/sitemap.xml", feedsHandler.Sitemap)
	app.Get("/rss.xml", feedsHandler.RSS)

	// Setup WebSocket routes. ServeTopic subscribes the connection and blocks
	// until the client disconnects.
	app.Get("/ws/submissions", websocket.New(func(c *websocket.Conn) {
		hub.ServeTopic(handlers.TopicAllSubmissions, c)
	}))

	app.Get("/ws/submissions/:id", authn.Optional(), func(c *fiber.Ctx) error {
		var subID int
		if _, err := fmt.Sscanf(c.Params("id"), "%d", &subID); err != nil || subID <= 0 {
			return fiber.NewError(fiber.StatusBadRequest, "invalid submission id")
		}
		ok, err := permService.CanSeeSubmissionDetail(c.Context(), int32(subID), middleware.UserID(c), middleware.IsStaff(c))
		if err != nil {
			return fiber.NewError(fiber.StatusNotFound, "submission not found")
		}
		if !ok {
			return fiber.NewError(fiber.StatusForbidden, "forbidden")
		}
		return websocket.New(func(conn *websocket.Conn) {
			hub.ServeTopic(handlers.TopicSubmission(subID), conn)
		})(c)
	})

	app.Get("/ws/contests/:id", authn.Optional(), func(c *fiber.Ctx) error {
		var contestID int
		if _, err := fmt.Sscanf(c.Params("id"), "%d", &contestID); err != nil || contestID <= 0 {
			return fiber.NewError(fiber.StatusBadRequest, "invalid contest id")
		}
		ok, err := permService.IsContestAccessible(c.Context(), int32(contestID), middleware.UserID(c), middleware.IsStaff(c))
		if err != nil || !ok {
			return fiber.NewError(fiber.StatusForbidden, "forbidden")
		}
		return websocket.New(func(conn *websocket.Conn) {
			hub.ServeTopic(handlers.TopicContest(contestID), conn)
		})(c)
	})

	app.Get("/ws/polygon/:id", authn.RequireAuth(), func(c *fiber.Ctx) error {
		var taskID int64
		if _, err := fmt.Sscanf(c.Params("id"), "%d", &taskID); err != nil || taskID <= 0 {
			return fiber.NewError(fiber.StatusBadRequest, "invalid task id")
		}
		var requestedBy sql.NullInt32
		if err := db.QueryRowContext(c.Context(), `SELECT requested_by FROM polygon_tasks WHERE id = $1`, taskID).Scan(&requestedBy); err != nil {
			return fiber.NewError(fiber.StatusNotFound, "polygon task not found")
		}
		if !middleware.IsStaff(c) && (!requestedBy.Valid || requestedBy.Int32 != middleware.UserID(c)) {
			return fiber.NewError(fiber.StatusForbidden, "forbidden")
		}
		return websocket.New(func(conn *websocket.Conn) {
			hub.ServeTopic(handlers.TopicPolygonTask(taskID), conn)
		})(c)
	})

	// 7. Graceful Shutdown
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-c
		log.Info("Gracefully shutting down...")
		if err := app.Shutdown(); err != nil {
			log.Error("Error shutting down Fiber server", "error", err)
		}
	}()

	// 8. Start Fiber App
	listenAddr := ":" + cfg.HTTP.Port
	log.Info("Starting HTTP server", "addr", listenAddr)
	if err := app.Listen(listenAddr); err != nil {
		log.Error("Failed to start HTTP server", "error", err)
	}
}
