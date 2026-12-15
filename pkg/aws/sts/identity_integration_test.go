//go:build integration

package sts

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCallerIdentityNamesTheCredentialsAccount(t *testing.T) {
	identity, err := CallerIdentity(context.Background())
	require.NoError(t, err)
	// LocalStack's default account, which its test credentials belong to.
	assert.Equal(t, "000000000000", identity.Account)
	assert.NotEmpty(t, identity.ARN)
}
