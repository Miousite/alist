package bootstrap

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	stdlog "log"
	"net"
	"strings"
	"syscall"
	"time"

	"github.com/alist-org/alist/v3/cmd/flags"
	"github.com/alist-org/alist/v3/internal/conf"
	"github.com/alist-org/alist/v3/internal/db"
	log "github.com/sirupsen/logrus"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

func InitDB() {
	logLevel := logger.Silent
	if flags.Debug || flags.Dev {
		logLevel = logger.Info
	}
	newLogger := logger.New(
		stdlog.New(log.StandardLogger().Out, "\r\n", stdlog.LstdFlags),
		logger.Config{
			SlowThreshold:             time.Second,
			LogLevel:                  logLevel,
			IgnoreRecordNotFoundError: true,
			Colorful:                  true,
		},
	)
	gormConfig := &gorm.Config{
		NamingStrategy: schema.NamingStrategy{
			TablePrefix: conf.Conf.Database.TablePrefix,
		},
		Logger: newLogger,
	}
	var dB *gorm.DB
	var err error
	if flags.Dev {
		dB, err = gorm.Open(sqlite.Open("file::memory:?cache=shared"), gormConfig)
		conf.Conf.Database.Type = "sqlite3"
	} else {
		database := conf.Conf.Database
		switch database.Type {
		case "sqlite3":
			{
				if !(strings.HasSuffix(database.DBFile, ".db") && len(database.DBFile) > 3) {
					log.Fatalf("db name error.")
				}
				dB, err = gorm.Open(sqlite.Open(fmt.Sprintf("%s?_journal=WAL&_vacuum=incremental",
					database.DBFile)), gormConfig)
			}
		case "mysql":
			{
				//[username[:password]@][protocol[(address)]]/dbname[?param1=value1&...&paramN=valueN]
				dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=True&loc=Local&tls=%s",
					database.User, database.Password, database.Host, database.Port, database.Name, database.SSLMode)
				if database.DSN != "" {
					dsn = database.DSN
				}
				dB, err = openMySQL(dsn, gormConfig)
			}
		case "postgres":
			{
				dsn := fmt.Sprintf("host=%s user=%s password=%s dbname=%s port=%d sslmode=%s TimeZone=Asia/Shanghai",
					database.Host, database.User, database.Password, database.Name, database.Port, database.SSLMode)
				if database.DSN != "" {
					dsn = database.DSN
				}
				dB, err = gorm.Open(postgres.Open(dsn), gormConfig)
			}
		default:
			log.Fatalf("not supported database type: %s", database.Type)
		}
	}
	if err != nil {
		log.Fatalf("failed to connect database:%s", err.Error())
	}
	db.Init(dB)
}

// A daemon restart can start the app before the database. Retry only the
// initial connection, never authentication errors, migrations or writes.
func openMySQL(dsn string, config *gorm.Config) (*gorm.DB, error) {
	pool, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := waitMySQL(ctx, pool.PingContext, time.Second); err != nil {
		pool.Close()
		return nil, err
	}

	dialect, ok := mysql.Open(dsn).(*mysql.Dialector)
	if !ok {
		pool.Close()
		return nil, errors.New("unexpected MySQL dialect")
	}

	dialect.Conn = pool
	db, err := gorm.Open(dialect, config)
	if err != nil {
		pool.Close()
	}

	return db, err
}

func waitMySQL(ctx context.Context, ping func(context.Context) error, interval time.Duration) error {
	for attempt := 0; ; attempt++ {
		err := ping(ctx)
		if err == nil {
			return nil
		}

		if ctx.Err() != nil {
			return ctx.Err()
		}

		var dns *net.DNSError
		if !errors.As(err, &dns) &&
			!errors.Is(err, syscall.ECONNREFUSED) &&
			!errors.Is(err, syscall.ENETUNREACH) &&
			!errors.Is(err, syscall.EHOSTUNREACH) &&
			!errors.Is(err, syscall.ETIMEDOUT) {
			return err
		}

		if attempt == 0 {
			log.Warn("MySQL not ready, retrying initial connection")
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}
