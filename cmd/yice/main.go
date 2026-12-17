package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"yice/internal/api"
	"yice/internal/backup"
	"yice/internal/reminder"
	"yice/internal/store"
	"yice/internal/version"
	"yice/internal/web"
)

func defaultDataDir() string {
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "yice")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".local", "share", "yice")
	}
	return "./data"
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

type commonFlags struct {
	dataDir   string
	dbPath    string
	addr      string
	tick      time.Duration
	cookieSec bool
}

func (c *commonFlags) bind(fs *flag.FlagSet, withServer bool) {
	fs.StringVar(&c.dataDir, "data-dir", envOr("YICE_DATA_DIR", defaultDataDir()), "data directory (SQLite, secret.key, setup-token, attachments)")
	fs.StringVar(&c.dbPath, "db", envOr("YICE_DB", ""), "explicit SQLite database path (overrides data-dir)")
	if withServer {
		fs.StringVar(&c.addr, "addr", envOr("YICE_ADDR", ":8080"), "HTTP listen address")
		fs.DurationVar(&c.tick, "tick", 15*time.Second, "reminder scheduler interval")
		fs.BoolVar(&c.cookieSec, "cookie-secure", envOr("YICE_COOKIE_SECURE", "") == "1", "force Secure session cookies")
	}
}

func (c *commonFlags) resolvedDB() string {
	if c.dbPath != "" {
		return c.dbPath
	}
	return filepath.Join(c.dataDir, "yice.db")
}

func openStore(c *commonFlags) (*store.Store, error) {
	if c.dbPath == "" {
		if err := os.MkdirAll(c.dataDir, 0o700); err != nil {
			return nil, fmt.Errorf("create data dir: %w", err)
		}
	} else if dir := filepath.Dir(c.dbPath); dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create data dir: %w", err)
		}
	}
	return store.Open(c.resolvedDB())
}

func main() {
	logger := log.New(os.Stderr, "yice: ", log.LstdFlags|log.LUTC)
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 {
		switch args[0] {
		case "serve", "admin", "setup-token", "reset-token", "backup", "version", "help":
			cmd = args[0]
			args = args[1:]
		}
	}
	var err error
	switch cmd {
	case "version":
		fmt.Println("yice", api.Version)
	case "help", "-h", "--help":
		usage()
	case "serve":
		err = runServe(args, logger)
	case "admin":
		err = runAdmin(args, logger)
	case "setup-token":
		// Backwards-friendly alias of `yice admin setup-token`.
		err = runAdmin(append([]string{"setup-token"}, args...), logger)
	case "reset-token":
		err = runAdmin(append([]string{"reset-password"}, args...), logger)
	case "backup":
		err = runBackup(args)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Printf("yice - 一册 服务端 (v%s)\n\n", version.Version)
	fmt.Print(`用法:
  yice serve [--addr :8080] [--data-dir DIR] [--db PATH] [--tick 15s] [--cookie-secure]
  yice admin setup-token [--data-dir DIR]                 重新生成一次性初始化令牌（仅未初始化时）
  yice admin reset-password --username NAME [--password NEW]   宿主机兜底重置密码
  yice admin enable --username NAME                       启用已停用账户
  yice backup create --to DIR                             创建整实例备份包 (.yicebak)
  yice backup restore FILE [--force]                      从备份包恢复（先停服务；--force 跳过停服检查）
  yice version
`)
}

func runServe(args []string, logger *log.Logger) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	var cf commonFlags
	cf.bind(fs, true)
	if err := fs.Parse(args); err != nil {
		return err
	}
	dbPath := cf.resolvedDB()
	if cf.dbPath == "" {
		if err := os.MkdirAll(cf.dataDir, 0o700); err != nil {
			return fmt.Errorf("create data dir: %w", err)
		}
	} else if dir := filepath.Dir(dbPath); dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create data dir: %w", err)
		}
	}
	instanceLock, err := backup.AcquireInstanceLock(dbPath)
	if err != nil {
		return fmt.Errorf("acquire instance lock: %w", err)
	}
	defer instanceLock.Close()
	st, err := openStore(&cf)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	raw, created, err := st.EnsureSetupToken(ctx, store.SetupTokenTTL)
	if err != nil {
		return fmt.Errorf("ensure setup token: %w", err)
	}
	initialized, err := st.IsInitialized(ctx)
	if err != nil {
		return err
	}
	if !initialized {
		if created {
			if err := st.WriteSetupTokenFile(raw); err != nil {
				return fmt.Errorf("write setup-token file: %w", err)
			}
			logger.Printf("SETUP REQUIRED: open %s/admin/setup and enter setup token from %s (valid 24h): %s",
				st.BaseURL(ctx), st.SetupTokenPath(), raw)
		} else {
			logger.Printf("SETUP REQUIRED: use the setup token from %s, or run 'yice admin setup-token' to regenerate", st.SetupTokenPath())
		}
	}

	sched := reminder.New(st, logger)
	sched.Tick = cf.tick
	go sched.Run(ctx)
	// Lightweight background retention (run at startup too so frequent restarts
	// still purge) and daily automatic backup with startup catch-up.
	go func() {
		purge := func() {
			_, _ = st.PurgeAudit(ctx, 180*24*time.Hour)
			_, _ = st.PurgeExpiredIdempotency(ctx)
			if retention := st.TombstoneRetention(ctx); retention > 0 {
				if _, err := st.PurgeTombstones(ctx, retention); err != nil && !errors.Is(err, context.Canceled) {
					logger.Printf("tombstone purge failed: %v", err)
				}
			}
		}
		purge()
		t := time.NewTicker(6 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				purge()
			}
		}
	}()
	go func() {
		runDailyBackup := func() {
			dir := st.BackupDir(ctx)
			due, err := backup.DailyBackupDue(dir, time.Now().UTC(), 24*time.Hour)
			if err != nil {
				logger.Printf("daily backup check failed: %v", err)
				return
			}
			if !due {
				return
			}
			if _, err := backup.Create(ctx, st, dir, st.BackupRetention(ctx)); err != nil {
				if !errors.Is(err, context.Canceled) {
					logger.Printf("daily backup failed: %v", err)
				}
			}
		}
		// Catch up on a missed daily backup right after startup, then check
		// hourly so a process restarted or started at any hour still backs up.
		runDailyBackup()
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				runDailyBackup()
			}
		}
	}()

	srv := api.New(st, logger)
	srv.CookieSecure = cf.cookieSec
	srv.AdminHandler = web.Handler()
	srv.Startup = api.StartupInfo{ListenAddr: cf.addr, DataDir: st.Dir, DBPath: st.Path, AdminPath: "/admin"}
	srv.SchedulerStats = sched.Stats
	httpSrv := &http.Server{
		Addr:              cf.addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		logger.Printf("listening on %s (db: %s)", cf.addr, cf.resolvedDB())
		errCh <- httpSrv.ListenAndServe()
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func runAdmin(args []string, logger *log.Logger) error {
	if len(args) == 0 {
		return errors.New("usage: yice admin <setup-token|reset-password|enable>")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "setup-token":
		fs := flag.NewFlagSet("admin setup-token", flag.ContinueOnError)
		var cf commonFlags
		cf.bind(fs, false)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		st, err := openStore(&cf)
		if err != nil {
			return err
		}
		defer st.Close()
		raw, err := st.CreateSetupToken(context.Background(), store.SetupTokenTTL)
		if err != nil {
			if errors.Is(err, store.ErrConflict) {
				return errors.New("instance already initialized; setup token is only available before first setup")
			}
			return err
		}
		if err := st.WriteSetupTokenFile(raw); err != nil {
			return err
		}
		fmt.Printf("setup_token=%s\n", raw)
		fmt.Printf("setup_token_file=%s\n", st.SetupTokenPath())
		fmt.Printf("expires_in=%s\n", store.SetupTokenTTL)
		return nil
	case "reset-password":
		fs := flag.NewFlagSet("admin reset-password", flag.ContinueOnError)
		var cf commonFlags
		cf.bind(fs, false)
		username := fs.String("username", "", "owner username")
		email := fs.String("email", "", "owner email")
		password := fs.String("password", "", "new password (random if omitted)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		login := *username
		if login == "" {
			login = *email
		}
		if login == "" {
			return errors.New("--username or --email is required")
		}
		pw := *password
		if pw == "" {
			b := make([]byte, 12)
			_, _ = rand.Read(b)
			pw = base64.RawURLEncoding.EncodeToString(b)
		}
		st, err := openStore(&cf)
		if err != nil {
			return err
		}
		defer st.Close()
		u, err := st.ResetPasswordDirect(context.Background(), login, pw)
		if err != nil {
			return err
		}
		_ = st.AddAudit(context.Background(), store.AuditLog{
			ActorType: "cli", Action: "admin.password_reset", TargetType: "user", TargetID: u.ID,
			Result: "success", ReasonCode: "cli", IP: "localhost", UserAgent: "cli",
		})
		fmt.Printf("username=%s\n", u.Username)
		fmt.Printf("new_password=%s\n", pw)
		fmt.Println("所有会话和 API token 已吊销。")
		return nil
	case "enable":
		fs := flag.NewFlagSet("admin enable", flag.ContinueOnError)
		var cf commonFlags
		cf.bind(fs, false)
		username := fs.String("username", "", "owner username")
		email := fs.String("email", "", "owner email")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		login := *username
		if login == "" {
			login = *email
		}
		if login == "" {
			return errors.New("--username or --email is required")
		}
		st, err := openStore(&cf)
		if err != nil {
			return err
		}
		defer st.Close()
		var u *store.User
		if strings.Contains(login, "@") {
			u, err = st.GetUserByEmail(context.Background(), login)
		} else {
			u, err = st.GetUserByUsername(context.Background(), login)
		}
		if err != nil {
			return err
		}
		if _, err := st.SetOwnerDisabled(context.Background(), u.ID, false, ""); err != nil {
			return err
		}
		_ = st.AddAudit(context.Background(), store.AuditLog{
			ActorType: "cli", Action: "admin.enable", TargetType: "user", TargetID: u.ID,
			Result: "success", ReasonCode: "cli", IP: "localhost", UserAgent: "cli",
		})
		fmt.Printf("enabled username=%s\n", u.Username)
		return nil
	default:
		return fmt.Errorf("unknown admin subcommand %q", sub)
	}
}

func runBackup(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: yice backup <create|restore>")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "create":
		fs := flag.NewFlagSet("backup create", flag.ContinueOnError)
		var cf commonFlags
		cf.bind(fs, false)
		to := fs.String("to", "", "target directory (defaults to configured backup dir)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		st, err := openStore(&cf)
		if err != nil {
			return err
		}
		defer st.Close()
		dir := *to
		if dir == "" {
			dir = st.BackupDir(context.Background())
		}
		b, err := backup.Create(context.Background(), st, dir, st.BackupRetention(context.Background()))
		if err != nil {
			return err
		}
		_ = st.AddAudit(context.Background(), store.AuditLog{
			ActorType: "cli", Action: "backup.created", TargetType: "instance", TargetID: b.Name,
			Result: "success", ReasonCode: "cli", IP: "localhost", UserAgent: "cli",
		})
		fmt.Printf("backup=%s\nsha256=%s\nsize=%d\n", b.Path, b.Manifest.Checksum, b.Size)
		return nil
	case "restore":
		fs := flag.NewFlagSet("backup restore", flag.ContinueOnError)
		var cf commonFlags
		cf.bind(fs, false)
		force := fs.Bool("force", false, "force restore even if the service lock or WAL/SHM files remain")
		// Allow flags both before and after the bundle path (Go's flag package
		// stops at the first positional argument).
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			rest = append(append([]string{}, rest[1:]...), rest[0])
		}
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return errors.New("usage: yice backup restore <file> [--data-dir DIR] [--db PATH] [--force]")
		}
		bundlePath := fs.Arg(0)
		if cf.dbPath == "" {
			if err := os.MkdirAll(cf.dataDir, 0o700); err != nil {
				return err
			}
		}
		dbPath := cf.resolvedDB()
		if *force {
			fmt.Fprintln(os.Stderr, "warning: --force set; skipping service-stopped safety check")
		}
		manifest, err := backup.RestoreWithOptions(bundlePath, dbPath, backup.RestoreOptions{Force: *force})
		if err != nil {
			return err
		}
		st, err := store.Open(dbPath)
		if err != nil {
			return err
		}
		defer st.Close()
		ctx := context.Background()
		if err := st.RevokeAllAuth(ctx); err != nil {
			return err
		}
		_ = st.AddAudit(ctx, store.AuditLog{
			ActorType: "cli", Action: "backup.restored", TargetType: "instance", TargetID: filepath.Base(bundlePath),
			Result: "success", ReasonCode: stringHex(manifest.Checksum), IP: "localhost", UserAgent: "cli",
		})
		fmt.Printf("restored_from=%s\nchecksum=%s\nall_sessions_and_tokens_revoked=true\n", bundlePath, manifest.Checksum)
		fmt.Println("请使用原密码重新登录；若主密钥缺失，需重配 SMTP/Bark。")
		return nil
	default:
		return fmt.Errorf("unknown backup subcommand %q", sub)
	}
}

func stringHex(s string) string {
	if len(s) > 16 {
		return s[:16]
	}
	return hex.EncodeToString([]byte(s))
}
