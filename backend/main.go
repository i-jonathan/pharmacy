package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"pharmacy/adapter/http/middleware"
	"pharmacy/adapter/http/router"
	"pharmacy/adapter/websocket"
	"pharmacy/config"
	"pharmacy/httperror"
	"pharmacy/internal/backup"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"pharmacy/repository"
	"pharmacy/service"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

//go:embed template/*.html
var templateFS embed.FS

//go:embed all:template/static/**
var embeddedStatic embed.FS

//go:embed template/static/dist/.vite/manifest.json
var manifestFS embed.FS

var tmpl *template.Template

type ViteManifestEntry struct {
	File    string `json:"file"`
	Name    string `json:"name"`
	Src     string `json:"src"`
	IsEntry bool   `json:"isEntry"`
}

var viteManifest map[string]ViteManifestEntry

// loadedSettingsFiles are the settings files config.Load read, for subcommands' messages.
var loadedSettingsFiles []string

func main() {
	conf, settingsFiles, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "settings: "+err.Error())
		if len(os.Args) < 2 {
			// The server: a Windows service has no console, so say why in app.log too.
			logStartupFailure("settings: " + err.Error())
		}
		// Restoring a backup can't wait for the settings to be fixed: decrypt-backup asks for
		// the password when it has none.
		if len(os.Args) < 2 || os.Args[1] != "decrypt-backup" {
			os.Exit(1)
		}
		conf = &config.Config{}
	}
	config.Conf = conf
	loadedSettingsFiles = settingsFiles
	if len(os.Args) > 1 && os.Args[1] == "create-admin" {
		os.Exit(runCreateAdmin(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "decrypt-backup" {
		os.Exit(runDecryptBackup(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(runHealthcheck(healthcheckURL(config.Conf.Port)))
	}
	os.Exit(run(settingsFiles))
}

// logStartupFailure appends msg to app.log, where run logs, for a failure before run starts.
func logStartupFailure(msg string) {
	f, err := os.OpenFile("app.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0666)
	if err != nil {
		return
	}
	defer f.Close()
	log.New(f, "", log.LstdFlags).Println(msg)
}

// run serves until a stop signal (Ctrl+C, or SIGTERM from docker stop or a service manager),
// then shuts down gracefully (T-027) and returns the exit code.
// settingsFiles are the settings files config.Load read.
func run(settingsFiles []string) int {
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	// Once stopping, a second Ctrl+C ends the process at once instead of waiting.
	context.AfterFunc(ctx, stopSignals)

	file, err := os.OpenFile("app.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0666)

	if err != nil {
		log.Fatalf("failed to open log file: %v", err)
	}
	// Left open: a backup Stop gave up on may still log after run returns; exit closes it.

	log.SetOutput(file)

	if err := config.Conf.ValidateForServer(settingsFiles); err != nil {
		// On the console too, like a taken port: the service would otherwise stop with no word.
		msg := "settings: " + err.Error()
		log.Println(msg)
		fmt.Fprintln(os.Stderr, msg)
		return 1
	}
	if len(settingsFiles) == 0 {
		log.Println("settings: from the environment only; no settings file found")
	} else {
		log.Println("settings: read " + strings.Join(settingsFiles, ", ") +
			" (the environment takes precedence)")
	}

	parseTemplates()
	loadManifest()
	subFS, err := fs.Sub(embeddedStatic, "template/static")
	if err != nil {
		log.Fatal(err)
	}
	store, err := repository.InitStore()
	if err != nil {
		log.Fatal(err)
	}

	// The pharmacy's name and receipt details (T-030), read by every page from memory.
	storeSettings := service.NewStoreSettingsService(store)
	storeSettings.Get(context.Background()) // read once now, so the first pages have the name

	r := router.InitRouter()
	r.HandleFunc("GET /csrf-token", middleware.CSRFTokenHandler)
	staticHandler := http.FileServer(http.FS(subFS))
	r.Handle("/static/", http.StripPrefix("/static/", staticHandler))

	// One access service for the whole server: its cache is what admin changes clear.
	accessService := service.NewAccessService(store)
	auth := middleware.Auth(accessService)

	userService := service.NewUserService(store)
	userRouter := router.InitUserRouter(userService, accessService, tmpl)
	r.Handle("/user/", userRouter)

	dashboardService := service.NewDashboardService(store)
	dashboardRouter := router.InitDashboardRouter(dashboardService)
	r.Handle("/api/", auth(dashboardRouter))

	appRouter := router.InitAppRouter(tmpl)
	r.Handle("/app/", auth(appRouter))

	inventoryService := service.NewInventoryService(store)
	inventoryRouter := router.InitInventoryRouter(inventoryService, tmpl)
	r.Handle("/inventory/", auth(inventoryRouter))

	customerService := service.NewCustomerService(store)
	customerRouter := router.InitCustomerRouter(customerService, tmpl)
	r.Handle("/customers/", auth(customerRouter))

	healthCheckRouter := router.InitHealthCheckRouter(service.NewHealthCheckService(store))
	r.Handle(
		"/health-checks/",
		auth(healthCheckRouter),
	)

	saleService := service.NewSaleService(store)
	saleRouter := router.InitSalesRouter(saleService, tmpl)
	r.Handle("/sales/", auth(saleRouter))

	// Initialize WebSocket hub
	wsHub := websocket.StartHub()

	stockTakingService := service.NewStockTakingService(store)
	stockTakingRouter := router.InitStockTakingRouter(stockTakingService, tmpl, wsHub)
	r.Handle("/stock-taking/", auth(stockTakingRouter))

	// Listen before the backup start-up marks unfinished runs as stopped: a second copy of the
	// server (port taken) must exit before touching the running one's backup.
	ln, err := net.Listen("tcp", "0.0.0.0:"+config.Conf.Port)
	if err != nil {
		// On the console too: the log is only in app.log, and a second copy of the server would
		// otherwise close with no word.
		msg := fmt.Sprintf("listening on port %s: %v", config.Conf.Port, err)
		log.Println(msg)
		fmt.Fprintln(os.Stderr, msg)
		return 1
	}

	// Daily backups (T-026): made by the server itself, since the shop's machine is often off at
	// night and offline. See docs/backups.md.
	backupDir := config.Conf.BackupDir
	if backupDir == "" {
		backupDir = service.DefaultBackupDir()
	}
	backupService := service.NewBackupService(store, service.BackupConfig{
		Enabled:  config.Conf.BackupEnabled,
		Dir:      backupDir,
		CopyDir:  config.Conf.BackupCopyDir,
		Password: config.Conf.BackupPassword,
		KeepDays: config.Conf.BackupKeepDays,
		PgBinDir: config.Conf.PgBinDir,
		Conn: backup.Conn{
			Host: config.Conf.DBHost, Port: config.Conf.DBPort, User: config.Conf.DBUser,
			Password: config.Conf.DBPass, Name: config.Conf.DBName,
		},
	})
	// Not the signal's context: a scheduled backup, like a manual one, runs on through the drain
	// and ends at backupService.Stop below.
	backupService.Start(context.Background())

	adminService := service.NewAdminService(store, accessService)
	adminRouter := router.InitAdminRouter(adminService, backupService, storeSettings, tmpl)
	r.Handle("/admin/", auth(
		middleware.RequirePermissions(
			constant.RequireAllPermissions, constant.AdminAccessPermissionKey,
		)(
			adminRouter,
		),
	))

	r.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			httperror.NotFound("Page Not Found", nil).Render(w, r, tmpl)
			return
		}
		http.Redirect(w, r, "/app/", http.StatusSeeOther)
	})

	middlewareStack := requestStack(storeSettings.Get)

	// /ws skips the stack (Logging's writer cannot hijack the upgrade) but still needs a session.
	wsRouter := router.InitWebSocketRouter(wsHub, accessService)

	// Apply middleware to main router
	mainHandler := middlewareStack(r)

	// /healthz and /readyz (T-027) skip the stack too: no session or CSRF, and not logged.
	draining := new(atomic.Bool)
	healthRouter := router.HealthHandler(store.Data, draining)

	// Combine main router (with middleware) and WebSocket router (with its own session check)
	finalHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ws":
			wsRouter.ServeHTTP(w, r)
		case "/healthz", "/readyz":
			healthRouter.ServeHTTP(w, r)
		default:
			mainHandler.ServeHTTP(w, r)
		}
	})

	server := &http.Server{
		Handler:           finalHandler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
	log.Println("Listening on port " + config.Conf.Port + "...")
	code := 0
	if err := serve(ctx, server, ln, shutdownGrace, draining); err != nil {
		log.Println("server:", err)
		code = 1
	}

	// Not a RegisterOnShutdown hook: Shutdown doesn't wait for those, so the process could exit
	// before the close frames are sent.
	wsHub.CloseAll()
	backupStop, cancel := context.WithTimeout(context.Background(), backupStopGrace)
	defer cancel()
	if err := backupService.Stop(backupStop); err != nil {
		log.Println("backup: not stopped in time:", err)
	}
	if err := store.Data.Close(); err != nil {
		log.Println("closing the database:", err)
	}
	log.Println("Stopped.")
	return code
}

// requestStack is the middleware every request goes through, outermost first.
func requestStack(settings func(context.Context) types.StoreSettings) middleware.Middleware {
	return middleware.CreateStack(
		// First, so every page, error page and static file carries the headers (T-151).
		middleware.SecurityHeaders,
		// Before anything reads a body, so nothing can read an unbounded one (T-152). The routes in
		// router.OwnBodyLimitPaths cap their own, larger bodies.
		middleware.LimitBody(middleware.MaxRequestBody, router.OwnBodyLimitPaths...),
		middleware.CSRFMiddleware,
		middleware.Logging,
		// After Logging, so the occasional read of the settings shows in a request's time.
		middleware.StoreSettings(settings),
	)
}

func parseTemplates() {
	var err error
	tmpl, err = template.New("").Funcs(template.FuncMap{
		"formatDate": func(v any) string {
			switch t := v.(type) {
			case time.Time:
				if t.IsZero() {
					return "-"
				}
				return t.Format("January 2, 2006")
			case *time.Time:
				if t == nil || t.IsZero() {
					return "-"
				}
				return t.Format("January 2, 2006")
			default:
				return "-"
			}
		},
		"formatPrice": func(v int) string {
			naira := float64(v) / 100.0
			s := fmt.Sprintf("%.2f", naira) // e.g. "12500.00"

			// Insert commas manually
			parts := strings.Split(s, ".")
			intPart := parts[0]
			decPart := parts[1]

			// walk from the right, insert commas every 3 digits
			var out []byte
			for i, d := range intPart {
				if (len(intPart)-i)%3 == 0 && i != 0 {
					out = append(out, ',')
				}
				out = append(out, byte(d))
			}

			return string(out) + "." + decPart
		},
		"hasPerm": func(perms map[string]bool, permissionKey string) bool {
			return perms[permissionKey]
		},
		"toJSON": func(v any) template.JS {
			b, err := json.Marshal(v)
			if err != nil {
				log.Println(err)
				return template.JS("null")
			}
			return template.JS(b)
		},
		"ViteAsset": viteAsset,
	}).ParseFS(templateFS, "template/*.html")
	if err != nil {
		panic("failed to parse templates: " + err.Error())
	}
}

func loadManifest() {
	data, err := manifestFS.ReadFile("template/static/dist/.vite/manifest.json")
	if err != nil {
		log.Fatalf("unable to read manifest file: %v", err)
	}

	err = json.Unmarshal(data, &viteManifest)
	if err != nil {
		log.Fatalf("failed to parse manifest: %v", err)
	}
}

func viteAsset(entry string) string {
	if e, ok := viteManifest[entry]; ok {
		return "/static/dist/" + e.File
	}
	return ""
}
