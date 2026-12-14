package main

import (
	"context"
	"embed"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"uriexpress/internal/express"
)

//go:embed web/dist
var bundle embed.FS

func required(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("missing %s", key)
	}
	return v
}

func main() {
	file := flag.String("config", "config.yaml", "YAML configuration")
	gateway := flag.Bool("nginx", false, "render the gateway configuration")
	flag.Parse()
	cfg, err := express.LoadConfig(*file)
	if err != nil {
		log.Fatal(err)
	}
	if *gateway {
		if err = express.RenderGateway(os.Stdout, cfg, required("GATEWAY_SECRET")); err != nil {
			log.Fatal(err)
		}
		return
	}
	dsn := driver.NewConfig()
	dsn.Net = "tcp"
	dsn.Addr = required("MYSQL_ADDR")
	dsn.User = required("MYSQL_USER")
	dsn.Passwd = required("MYSQL_PASSWORD")
	dsn.DBName = required("MYSQL_DATABASE")
	dsn.ParseTime = true
	dsn.Timeout = 4 * time.Second
	dsn.ReadTimeout = 8 * time.Second
	dsn.WriteTimeout = 8 * time.Second
	db, err := gorm.Open(mysql.Open(dsn.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		log.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()
	conn.SetMaxIdleConns(10)
	conn.SetMaxOpenConns(40)
	conn.SetConnMaxLifetime(5 * time.Minute)
	cache := redis.NewClient(&redis.Options{Addr: required("REDIS_ADDR"), Password: required("REDIS_PASSWORD"), DialTimeout: 2 * time.Second, ReadTimeout: time.Second, MaxRetries: -1})
	defer cache.Close()
	if err = cache.Ping(context.Background()).Err(); err != nil {
		log.Fatal(err)
	}
	s, err := express.New(db, cache, cfg, required("GATEWAY_SECRET"), required("HMAC_SECRET"), os.Getenv("INITIAL_ADMIN_USERNAME"), os.Getenv("INITIAL_ADMIN_PASSWORD"))
	if err != nil {
		log.Fatal(err)
	}
	assets, err := fs.Sub(bundle, "web/dist")
	if err != nil {
		log.Fatal(err)
	}
	handler, err := s.Handler(assets)
	if err != nil {
		log.Fatal(err)
	}
	server := http.Server{Addr: ":8080", Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 65 * time.Second, WriteTimeout: 40 * time.Second, MaxHeaderBytes: 32 << 10}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	audit, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Audit(audit); close(done) }()
	go func() {
		log.Print("UriExpress listening on :8080")
		if err := server.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	timeout, finish := context.WithTimeout(context.Background(), 10*time.Second)
	defer finish()
	server.Shutdown(timeout)
	cancel()
	<-done
}
