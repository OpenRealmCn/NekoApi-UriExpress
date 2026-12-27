package main

import (
	"context"
	"crypto/tls"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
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

func enabled(key string) bool {
	v := os.Getenv(key)
	if v == "" {
		return false
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		log.Fatalf("%s must be true or false", key)
	}
	return b
}

func redisOptions() *redis.Options {
	opts := &redis.Options{
		Addr:        required("REDIS_ADDR"),
		Username:    os.Getenv("REDIS_USERNAME"),
		Password:    os.Getenv("REDIS_PASSWORD"),
		DialTimeout: 2 * time.Second,
		ReadTimeout: time.Second,
		MaxRetries:  -1,
	}
	if v := os.Getenv("REDIS_DB"); v != "" {
		index, err := strconv.Atoi(v)
		if err != nil || index < 0 {
			log.Fatal("REDIS_DB must be a non-negative integer")
		}
		opts.DB = index
	}
	if enabled("REDIS_TLS") {
		opts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	return opts
}

func checkRedis(ctx context.Context, cache *redis.Client) error {
	err := cache.Ping(ctx).Err()
	switch {
	case err == nil:
		return nil
	case redis.HasErrorPrefix(err, "NOAUTH") && cache.Options().Password == "":
		return errors.New("Redis NOAUTH：实例要求认证，app 未收到 REDIS_PASSWORD。请在 .env 填写该实例的密码并重建 app 容器")
	case redis.HasErrorPrefix(err, "WRONGPASS"):
		return errors.New("Redis WRONGPASS：实例拒绝了凭据。请核对 REDIS_ADDR、REDIS_USERNAME 和 REDIS_PASSWORD，使用默认用户时用户名可留空")
	case redis.IsAuthError(err):
		return errors.New("Redis 认证失败，请检查 REDIS_ADDR、REDIS_USERNAME 和 REDIS_PASSWORD")
	default:
		return fmt.Errorf("Redis 启动检查失败：%w", err)
	}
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
		if peer := os.Getenv("GATEWAY_BRIDGE_IP"); peer != "" && cfg.GatewayIngress == nil {
			cfg.GatewayIngress = []string{peer}
		}
		if err = express.RenderGateway(os.Stdout, cfg, required("GATEWAY_SECRET")); err != nil {
			log.Fatal(err)
		}
		return
	}
	cfg.GatewayOnly = enabled("GATEWAY_ONLY")
	dsn := driver.NewConfig()
	dsn.Net = "tcp"
	dsn.Addr = required("MYSQL_ADDR")
	dsn.User = required("MYSQL_USER")
	dsn.Passwd = required("MYSQL_PASSWORD")
	dsn.DBName = required("MYSQL_DATABASE")
	if enabled("MYSQL_TLS") {
		dsn.TLSConfig = "true"
	}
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
	cache := redis.NewClient(redisOptions())
	defer cache.Close()
	if err = checkRedis(context.Background(), cache); err != nil {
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
	go s.Traffic(audit)
	go s.SweepBilling(audit)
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
