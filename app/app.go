package app

import (
	"context"
	"database/sql"
	"echo/tui"
	"echo/workers"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	echoDB "echo/db"
	repo "echo/db/repository"

	tea "charm.land/bubbletea/v2"
	"charm.land/log/v2"
	"charm.land/ssh"
	"charm.land/wish/v2"
	"charm.land/wish/v2/activeterm"
	"charm.land/wish/v2/bubbletea"
	"charm.land/wish/v2/logging"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
)

const (
	host = "0.0.0.0"
	port = "4242"
)

type App struct {
	*ssh.Server
	db *sql.DB

	ClientsStatus     map[int32]clientStatus
	CentralHubReqChan chan workers.ClientHubReq

	ComHub *workers.ComunicationHub

	userRepo repo.UserRepository
	msgsRepo repo.MessageRepository
}

func NewApp() *App {
	err := godotenv.Load()

	//if err != nil {
	//	log.Fatal("Error loading .env file, relying on environment variables", "error", err)
	//}
	app := new(App)
	s, err := wish.NewServer(
		wish.WithAddress(net.JoinHostPort(host, port)),
		wish.WithHostKeyPath(".ssh/id_ed25519"),
		// currently accepts all public keys but in the app there will be banning logic
		ssh.PublicKeyAuth(func(ssh.Context, ssh.PublicKey) bool { return true }),
		ssh.PasswordAuth(func(ssh.Context, string) bool { return false }),
		wish.WithMiddleware(
			app.echoMiddleware(),
			activeterm.Middleware(),
			logging.Middleware(),
		),
	)
	if err != nil {
		log.Error("Could not creat the server", "error", err)
	}

	app.Server = s

	app.ClientsStatus = make(map[int32]clientStatus)

	app.CentralHubReqChan = make(chan workers.ClientHubReq, 4096)

	app.ComHub = workers.NewComunicationHub(app.CentralHubReqChan)

	app.dbSetup()

	return app
}

/*
		TODO: the context here need to be handled in a better way, meaning that the context need to be actually linked
	 	with the server and used how i should be, a way for the go routine to know that the party is over and exit accordingly.
*/
func (a *App) LaunchWorkers() {
	ctx := context.Background()
	go a.ComHub.Run(ctx)
	// go msgsWriterHub.Run(ctx)
	// go msgsJanitor(ctx)
}

func (a *App) dbSetup() {
	dbHost := os.Getenv("DB_HOST")
	dbPort := os.Getenv("DB_PORT")
	dbUser := os.Getenv("DB_USER")
	dbPassword := os.Getenv("DB_PASSWORD")
	dbName := os.Getenv("DB_NAME")
	dbSSLMode := os.Getenv("DB_SSLMODE")

	if dbHost == "" || dbPort == "" || dbUser == "" || dbPassword == "" || dbName == "" {
		log.Fatal("Database configuration environment variables are not fully set.")
	}
	if dbSSLMode == "" {
		dbSSLMode = "disable"
		log.Warn("DB_SSLMODE not set, defaulting to 'disable'. Ensure this is secure for production.")
	}

	dsn := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		dbHost, dbPort, dbUser, dbPassword, dbName, dbSSLMode)

	log.Info("Connecting to PostgreSQL database...")
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		log.Fatalf("Failed to open PostgreSQL database: %v", err)
	}

	// Configure connection pool
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(15)
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetConnMaxIdleTime(30 * time.Minute)

	log.Info("Pinging database...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		log.Fatalf("❌ Failed to ping PostgreSQL database: %v", err)
	}
	log.Info("✅ PostgreSQL Database connection successful.")

	echoDB.RunMigration(db)

	userRepo := repo.NewPostgresUserRepository(db)
	echoDB.RunUserSeed(context.Background(), userRepo) // seeding the database for testing

	a.userRepo = userRepo
	a.msgsRepo = repo.NewPostgresMessageRepository(db)
	a.db = db
}

// this function is responsible of starting and handling shutting down the server
// gracefully after recieving interuption signal or crashing, what ever
// the case it will help do the needed clean up.
func (a *App) Start() {
	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGINT, syscall.SIGTERM)
	log.Info("Starting SSH server", "host", host, "port", port)
	go func() {
		if err := a.ListenAndServe(); err != nil && !errors.Is(err, ssh.ErrServerClosed) {
			log.Error("Could not start server", "error", err)
			done <- nil
		}
	}()

	<-done
	log.Info("Stopping SSH server")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer func() { cancel() }()

	if err := a.Shutdown(ctx); err != nil {
		log.Error("Could not stop server", "error", err)
	}
	if err := a.db.Close(); err != nil {
		log.Error("Could not close database", "error", err)
	}
}

func (a *App) echoMiddleware() wish.Middleware {

	teaHandler := func(s ssh.Session) *tea.Program {

		//pty, _, _ := s.Pty()
		fmt.Println("User: ", s.User())
		//fmt.Println(s.RemoteAddr().String())
		//fmt.Println(s.LocalAddr().String())
		//fmt.Println(s.Environ())
		fmt.Println("public key: ", s.PublicKey())

		m := tui.InitialRootModel(a.userRepo, a.CentralHubReqChan)

		return tea.NewProgram(m, bubbletea.MakeOptions(s)...)
	}

	return bubbletea.MiddlewareWithProgramHandler(teaHandler)
}
