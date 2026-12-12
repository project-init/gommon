package postgres

import (
	"context"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_connectionString_PoolDurations(t *testing.T) {
	// BuildAuthToken only signs locally, so static credentials are enough; nothing calls AWS.
	iam := &IAMConfig{
		Credentials: credentials.NewStaticCredentialsProvider("akid", "secret", ""),
		Region:      "us-east-1",
	}

	tests := []struct {
		name         string
		value        *string
		iam          *IAMConfig
		wantLifetime string
		wantIdleTime string
		wantErr      bool
	}{
		{name: "unset with IAM defaults to 14m", value: nil, iam: iam, wantLifetime: "14m", wantIdleTime: "14m"},
		{name: "unset without IAM defaults to 14m", value: nil, iam: nil, wantLifetime: "14m", wantIdleTime: "14m"},
		{name: "under the cap with IAM is honored", value: new("5m"), iam: iam, wantLifetime: "5m", wantIdleTime: "5m"},
		{name: "exactly 14m with IAM is honored", value: new("14m"), iam: iam, wantLifetime: "14m", wantIdleTime: "14m"},
		{name: "just over 14m with IAM is capped", value: new("14m30s"), iam: iam, wantLifetime: "14m", wantIdleTime: "14m"},
		{name: "well over 14m with IAM is capped", value: new("1h"), iam: iam, wantLifetime: "14m", wantIdleTime: "14m"},
		{name: "over 14m without IAM is honored", value: new("1h"), iam: nil, wantLifetime: "1h", wantIdleTime: "1h"},
		{name: "non-minute units are accepted", value: new("90s"), iam: iam, wantLifetime: "90s", wantIdleTime: "90s"},
		{name: "invalid duration is an error", value: new("bogus"), iam: iam, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &ConnectionConfig{
				Host:            "localhost",
				Port:            "5432",
				User:            "user",
				Database:        "db",
				Password:        "password",
				MaxConnLifetime: tt.value,
				MaxConnIdleTime: tt.value,
			}

			got, err := connectionString(context.Background(), cfg, tt.iam)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}

			require.NoError(t, err)
			// The trailing space / end-of-string anchors stop "14m" from also matching "14m30s".
			assert.Contains(t, got, "pool_max_conn_lifetime="+tt.wantLifetime+" ")
			assert.True(t, strings.HasSuffix(got, "pool_max_conn_idle_time="+tt.wantIdleTime),
				"want idle time %q in %q", tt.wantIdleTime, got)
		})
	}
}
