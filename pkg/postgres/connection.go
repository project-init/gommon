package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/rds/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	gerror "github.com/project-init/gommon/pkg/errors"
)

type ConnectionConfig struct {
	Host     string
	Port     string
	User     string
	Database string
	Password string

	MaxConnections  *int
	MinConnections  *int
	MaxConnLifetime *string
	MaxConnIdleTime *string
	// MaxConnLifetimeJitter adds a random duration in [0, jitter) to each connection's MaxConnLifetime so that
	// connections (across pods) do not all expire at the same time. Unset means no jitter.
	MaxConnLifetimeJitter *string
}
type IAMConfig struct {
	Credentials aws.CredentialsProvider
	Region      string
}

const (
	defaultPoolDuration = "14m"
	maxIAMPoolDuration  = time.Hour
)

// NewConnection Creates a connection pool to the database defined in the ConnectionConfig. If an IAMConfig is given,
// then it is assumed to be using rds connect, and MaxConnLifetime and MaxConnIdleTime are capped at 1h (default 14m),
// and MaxConnLifetimeJitter is capped so that MaxConnLifetime + MaxConnLifetimeJitter stays within 1h.
func NewConnection(ctx context.Context, connectionConfig *ConnectionConfig, iamConfig *IAMConfig) (*pgxpool.Pool, error) {
	connStr, err := connectionString(ctx, connectionConfig, iamConfig)
	if err != nil {
		return nil, err
	}

	pgxCfg, err := pgxpool.ParseConfig(connStr)
	if err != nil {
		return nil, fmt.Errorf("parse postgres conn string: %w", err)
	}

	if iamConfig != nil {
		pgxCfg.BeforeConnect = func(ctx context.Context, config *pgx.ConnConfig) error {
			authToken, err := BuildAuthToken(ctx, *connectionConfig, *iamConfig)
			if err != nil {
				return err
			}
			config.Password = authToken
			return nil
		}
	}

	pool, err := pgxpool.NewWithConfig(ctx, pgxCfg)
	if err != nil {
		return nil, fmt.Errorf("%w: could not connect to postgres", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		return nil, fmt.Errorf("%w: could not ping postgres", err)
	}

	return pool, nil
}

func connectionString(ctx context.Context, connectionConfig *ConnectionConfig, iamConfig *IAMConfig) (string, error) {
	if connectionConfig == nil {
		return "", fmt.Errorf("%w: connection config is required", gerror.ErrPreconditionFailed)
	}

	maxConnections := 5
	minConnections := 1

	maxConnLifetime := defaultPoolDuration
	maxConnIdleTime := defaultPoolDuration

	if connectionConfig.MaxConnLifetime != nil {
		lifetime, err := time.ParseDuration(*connectionConfig.MaxConnLifetime)
		if err != nil {
			return "", fmt.Errorf("could not parse the MaxConnLifetime given: %w", err)
		}
		if iamConfig != nil && lifetime > maxIAMPoolDuration {
			maxConnLifetime = maxIAMPoolDuration.String()
		} else {
			maxConnLifetime = *connectionConfig.MaxConnLifetime
		}
	}

	maxConnLifetimeJitter := "0s"
	if connectionConfig.MaxConnLifetimeJitter != nil {
		jitter, err := time.ParseDuration(*connectionConfig.MaxConnLifetimeJitter)
		if err != nil {
			return "", fmt.Errorf("could not parse the MaxConnLifetimeJitter given: %w", err)
		}
		if jitter < 0 {
			return "", fmt.Errorf("%w: MaxConnLifetimeJitter must not be negative", gerror.ErrPreconditionFailed)
		}
		if iamConfig != nil {
			// Keep lifetime + jitter within the IAM cap.
			lifetime, err := time.ParseDuration(maxConnLifetime)
			if err != nil {
				return "", fmt.Errorf("could not parse the MaxConnLifetime given: %w", err)
			}
			jitter = min(jitter, max(maxIAMPoolDuration-lifetime, 0))
		}
		maxConnLifetimeJitter = jitter.String()
	}

	if connectionConfig.MaxConnIdleTime != nil {
		idleTime, err := time.ParseDuration(*connectionConfig.MaxConnIdleTime)
		if err != nil {
			return "", fmt.Errorf("could not parse the MaxConnIdleTime given: %w", err)
		}
		if iamConfig != nil && idleTime > maxIAMPoolDuration {
			maxConnIdleTime = maxIAMPoolDuration.String()
		} else {
			maxConnIdleTime = *connectionConfig.MaxConnIdleTime
		}
	}

	password := connectionConfig.Password
	sslMode := "disable"
	if iamConfig != nil {
		authToken, err := BuildAuthToken(ctx, *connectionConfig, *iamConfig)
		if err != nil {
			return "", err
		}
		password = authToken
		sslMode = "require"
	}

	if connectionConfig.MaxConnections != nil && *connectionConfig.MaxConnections > 0 {
		maxConnections = *connectionConfig.MaxConnections
	}
	if connectionConfig.MinConnections != nil && *connectionConfig.MinConnections > 0 {
		minConnections = *connectionConfig.MinConnections
	}

	hostInfo := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=%s", connectionConfig.Host, connectionConfig.Port, connectionConfig.User, password, connectionConfig.Database, sslMode)
	connectionInfo := fmt.Sprintf("pool_max_conns=%d pool_min_conns=%d pool_max_conn_lifetime=%s pool_max_conn_lifetime_jitter=%s pool_max_conn_idle_time=%s", maxConnections, minConnections, maxConnLifetime, maxConnLifetimeJitter, maxConnIdleTime)
	return fmt.Sprintf("%s %s", hostInfo, connectionInfo), nil
}

func BuildAuthToken(ctx context.Context, connectionConfig ConnectionConfig, iamConfig IAMConfig) (string, error) {
	return auth.BuildAuthToken(ctx, fmt.Sprintf("%s:%s", connectionConfig.Host, connectionConfig.Port), iamConfig.Region, connectionConfig.User, iamConfig.Credentials)
}
