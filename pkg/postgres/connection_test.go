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
		{name: "well under the cap with IAM is honored", value: new("5m"), iam: iam, wantLifetime: "5m", wantIdleTime: "5m"},
		{name: "past the old 14m cap with IAM is honored", value: new("14m30s"), iam: iam, wantLifetime: "14m30s", wantIdleTime: "14m30s"},
		{name: "exactly the 1h cap with IAM is honored", value: new("1h"), iam: iam, wantLifetime: "1h", wantIdleTime: "1h"},
		{name: "over the 1h cap with IAM is capped", value: new("1h30m"), iam: iam, wantLifetime: "1h0m0s", wantIdleTime: "1h0m0s"},
		{name: "over the 1h cap without IAM is honored", value: new("2h"), iam: nil, wantLifetime: "2h", wantIdleTime: "2h"},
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
