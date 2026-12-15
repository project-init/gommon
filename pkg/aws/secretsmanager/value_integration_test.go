//go:build integration

package secretsmanager

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPutValueThenValueRoundTrips(t *testing.T) {
	ctx := context.Background()
	name := "gommon-test-" + uuid.NewString()
	_, err := client().CreateSecret(ctx, &secretsmanager.CreateSecretInput{
		Name:         aws.String(name),
		SecretString: aws.String(`{"A":"old"}`),
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = client().DeleteSecret(context.Background(), &secretsmanager.DeleteSecretInput{
			SecretId:                   aws.String(name),
			ForceDeleteWithoutRecovery: aws.Bool(true),
		})
	})

	require.NoError(t, PutValue(ctx, name, `{"A":"new"}`))
	got, err := Value(ctx, name)
	require.NoError(t, err)
	assert.Equal(t, `{"A":"new"}`, got)
}

func TestValueOfAMissingSecretNamesIt(t *testing.T) {
	_, err := Value(context.Background(), "gommon-test-missing-"+uuid.NewString())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "gommon-test-missing-")
}
